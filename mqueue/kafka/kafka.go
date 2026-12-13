package kafka

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"github.com/qq1060656096/drugox/mqueue"
)

// Name 是本驱动注册的名字。
const Name = "kafka"

// defaultClientID 是没有配置 client_id 时发给 broker 的客户端 ID。
const defaultClientID = "drugox"

// topicReadyInterval 是 CreateTopics 建完 topic 后检查各分区是否已经有 leader 的间隔。
const topicReadyInterval = 100 * time.Millisecond

func init() {
	mqueue.Register(Name, open)
}

// options 是连接参数。
type options struct {
	// Brokers 是 broker 地址，至少一个；也可以写成逗号分隔的一个字符串，方便用 ${VAR} 从环境变量传入。
	Brokers []string `mapstructure:"brokers"`
	// ClientID 是发给 broker 的客户端 ID，出现在 broker 的日志和监控里，默认 drugox。
	ClientID string `mapstructure:"client_id"`
	// Username 是 SASL 认证的用户名，为空时不认证。
	Username string `mapstructure:"username"`
	// Password 是 SASL 认证的密码。
	Password string `mapstructure:"password"`
	// SASLMechanism 是 SASL 机制：plain（默认）、scram-sha-256 或 scram-sha-512。
	SASLMechanism string `mapstructure:"sasl_mechanism"`
	// TLS 为 true 时用 TLS 连接 broker，按系统的根证书校验 broker 的证书。
	TLS bool `mapstructure:"tls"`
	// CreateTopics 为 true 时 CreateTopics 按配置的分区数建 topic，给测试和本地开发用。
	// 默认 false：生产环境的 topic 由运维建，CreateTopics 返回 ErrUnsupported。
	CreateTopics bool `mapstructure:"create_topics"`
}

// conn 是 kafka 驱动的连接。发送、管理用一个共享的客户端；每次 Consume、Read 另建自己的客户端。
type conn struct {
	name   string
	base   []kgo.Opt // 各客户端共用的参数：broker、客户端 ID、认证、日志
	cl     *kgo.Client
	adm    *kadm.Client
	create bool
	logger *slog.Logger
}

// open 是驱动的 Factory。
func open(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
	var o options
	if err := mqueue.DecodeOptions(cfg.Options, &o); err != nil {
		return nil, err
	}
	base, err := o.clientOpts(cfg.Logger)
	if err != nil {
		return nil, err
	}
	cl, err := kgo.NewClient(append(slices.Clone(base),
		kgo.RecordPartitioner(kgo.ManualPartitioner()), // 分区由 mqueue 按 key 算好
		kgo.ProducerLinger(0),                          // Publish 是同步的，不等凑批，并发发送时照样会合批
	)...)
	if err != nil {
		return nil, err
	}
	return &conn{name: cfg.Name, base: base, cl: cl, adm: kadm.NewClient(cl), create: o.CreateTopics, logger: cfg.Logger}, nil
}

// clientOpts 校验参数，返回各客户端共用的 franz-go 参数。
func (o options) clientOpts(logger *slog.Logger) ([]kgo.Opt, error) {
	var brokers []string
	for _, b := range o.Brokers {
		for s := range strings.SplitSeq(b, ",") {
			if s = strings.TrimSpace(s); s != "" {
				brokers = append(brokers, s)
			}
		}
	}
	if len(brokers) == 0 {
		return nil, errors.New("brokers is required")
	}
	opts := []kgo.Opt{
		kgo.SeedBrokers(brokers...),
		kgo.ClientID(cmp.Or(o.ClientID, defaultClientID)),
		kgo.WithLogger(kgoLogger{logger}),
	}
	mech, err := o.sasl()
	if err != nil {
		return nil, err
	}
	if mech != nil {
		opts = append(opts, kgo.SASL(mech))
	}
	if o.TLS {
		opts = append(opts, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	return opts, nil
}

// sasl 按参数返回 SASL 机制，没有配置用户名时返回 nil。
func (o options) sasl() (sasl.Mechanism, error) {
	if o.Username == "" {
		if o.Password != "" || o.SASLMechanism != "" {
			return nil, errors.New("username is required when password or sasl_mechanism is set")
		}
		return nil, nil
	}
	switch strings.ToLower(cmp.Or(o.SASLMechanism, "plain")) {
	case "plain":
		return plain.Auth{User: o.Username, Pass: o.Password}.AsMechanism(), nil
	case "scram-sha-256":
		return scram.Auth{User: o.Username, Pass: o.Password}.AsSha256Mechanism(), nil
	case "scram-sha-512":
		return scram.Auth{User: o.Username, Pass: o.Password}.AsSha512Mechanism(), nil
	default:
		return nil, fmt.Errorf("unknown sasl_mechanism %q, use plain, scram-sha-256 or scram-sha-512", o.SASLMechanism)
	}
}

// Publish 写入 records，等所有 ISR 副本确认后返回。分区由 mqueue 算好；写入成功后位置是 offset 的十进制字符串，
// 时间截到毫秒（Kafka 保存的精度），和消费时读到的一样。topic 的 message.timestamp.type 是 LogAppendTime 时，
// 读到的是 broker 写入的时间，和这里的不一样。
func (c *conn) Publish(ctx context.Context, records []mqueue.Record) error {
	krs := make([]*kgo.Record, len(records))
	for i, r := range records {
		kr := &kgo.Record{Topic: r.Topic, Partition: int32(r.Partition), Value: r.Value, Timestamp: r.Time}
		if r.Key != "" {
			kr.Key = []byte(r.Key)
		}
		if kr.Value == nil {
			kr.Value = []byte{} // 写成长度为 0 的值而不是 null，在 compact 的 topic 里 null 表示删除这个 key
		}
		for _, h := range r.Headers {
			kr.Headers = append(kr.Headers, kgo.RecordHeader{Key: h.Key, Value: h.Value})
		}
		krs[i] = kr
	}
	if err := c.cl.ProduceSync(ctx, krs...).FirstErr(); err != nil {
		return err
	}
	for i, kr := range krs {
		records[i].Position = formatOffset(kr.Offset)
		records[i].Time = kr.Timestamp.Truncate(time.Millisecond)
	}
	return nil
}

// Topics 用元数据请求查 topic 是否存在、有几个分区，不会自动建 topic。
func (c *conn) Topics(ctx context.Context, names []string) ([]mqueue.TopicStatus, error) {
	if len(names) == 0 {
		return nil, nil
	}
	md, err := topicMetadata(ctx, c.cl, names...)
	if err != nil {
		return nil, err
	}
	out := make([]mqueue.TopicStatus, len(names))
	for i, name := range names {
		out[i].Name = name
		t, ok := md[name]
		err := kerr.ErrorForCode(t.ErrorCode)
		switch {
		case !ok || errors.Is(err, kerr.UnknownTopicOrPartition):
		case err != nil:
			return nil, fmt.Errorf("topic %s: %w", name, err)
		default:
			out[i].Exists, out[i].Partitions = true, len(t.Partitions)
		}
	}
	return out, nil
}

// topicMetadata 直接向 broker 发元数据请求，返回 topic 名 → 元数据，names 为空时查所有 topic。
// franz-go 的管理接口（kadm）查 topic 时用客户端缓存的元数据，可能是 5 秒前的，刚建、刚改、刚删的 topic 查不准；
// 这里不用缓存，也不触发 broker 自动建 topic。
func topicMetadata(ctx context.Context, cl *kgo.Client, names ...string) (map[string]kmsg.MetadataResponseTopic, error) {
	req := kmsg.NewPtrMetadataRequest()
	req.AllowAutoTopicCreation = false
	for _, name := range names {
		rt := kmsg.NewMetadataRequestTopic()
		rt.Topic = kmsg.StringPtr(name)
		req.Topics = append(req.Topics, rt)
	}
	resp, err := req.RequestWith(ctx, cl)
	if err != nil {
		return nil, err
	}
	out := make(map[string]kmsg.MetadataResponseTopic, len(resp.Topics))
	for _, t := range resp.Topics {
		if t.Topic != nil {
			out[*t.Topic] = t
		}
	}
	return out, nil
}

// CreateTopics 在 create_topics 为 true 时建出还不存在的 topic：分区数按配置，副本数和保留时间用 broker 的默认值；
// 等各分区都有了 leader 再返回，之后马上发送不会报 topic 不存在。create_topics 为 false 时返回 ErrUnsupported。
func (c *conn) CreateTopics(ctx context.Context, specs []mqueue.TopicSpec) error {
	if !c.create {
		return fmt.Errorf("kafka topics are created by the operators, set create_topics to true to create them in tests: %w", mqueue.ErrUnsupported)
	}
	names := make([]string, 0, len(specs))
	for _, s := range specs {
		_, err := c.adm.CreateTopic(ctx, int32(s.Partitions), -1, nil, s.Name)
		if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
			return fmt.Errorf("create topic %s: %w", s.Name, err)
		}
		names = append(names, s.Name)
	}
	return waitForLeaders(ctx, func() (bool, error) { return c.topicsReady(ctx, names) })
}

// waitForLeaders 等待元数据收敛；上下文取消时不再进行下一次查询。
func waitForLeaders(ctx context.Context, readyFn func() (bool, error)) error {
	for {
		ready, err := readyFn()
		if err != nil || ready {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(topicReadyInterval):
		}
	}
}

// topicsReady 报告 names 里的 topic 是否都已经存在、每个分区都有 leader。
func (c *conn) topicsReady(ctx context.Context, names []string) (bool, error) {
	md, err := topicMetadata(ctx, c.cl, names...)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		t, ok := md[name]
		if !ok || t.ErrorCode != 0 || len(t.Partitions) == 0 {
			return false, nil
		}
		for _, p := range t.Partitions {
			if p.ErrorCode != 0 || p.Leader < 0 {
				return false, nil
			}
		}
	}
	return true, nil
}

// Lag 用消费组提交的 offset 和各分区的起止 offset 算积压。没有提交过的分区从还保留着的最早一条算起；
// 提交的位置之前的记录已经按保留时间删掉时，也从最早一条算起。
func (c *conn) Lag(ctx context.Context, group string, topics []string) ([]mqueue.PartitionLag, error) {
	topics = slices.Compact(slices.Sorted(slices.Values(topics)))
	if len(topics) == 0 {
		return nil, nil
	}
	committed, err := c.adm.FetchOffsetsForTopics(ctx, group, topics...)
	if err != nil {
		return nil, err
	}
	starts, ends, err := c.bounds(ctx, topics...)
	if err != nil {
		return nil, err
	}
	var out []mqueue.PartitionLag
	for _, t := range topics {
		for _, p := range slices.Sorted(maps.Keys(ends[t])) {
			l := mqueue.PartitionLag{Topic: t, Partition: int(p)}
			from := starts[t][p].Offset
			if o, ok := committed.Lookup(t, p); ok && o.At >= 0 {
				if o.At > 0 {
					l.Committed = formatOffset(o.At - 1)
				}
				from = max(from, o.At)
			}
			l.Lag = max(ends[t][p].Offset-from, 0)
			out = append(out, l)
		}
	}
	return out, nil
}

// bounds 返回 topics 各分区还保留着的最早一条的 offset 和下一条要写入的 offset。
func (c *conn) bounds(ctx context.Context, topics ...string) (starts, ends kadm.ListedOffsets, err error) {
	if starts, err = c.adm.ListStartOffsets(ctx, topics...); err == nil {
		err = starts.Error()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("list start offsets: %w", err)
	}
	if ends, err = c.adm.ListEndOffsets(ctx, topics...); err == nil {
		err = ends.Error()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("list end offsets: %w", err)
	}
	return starts, ends, nil
}

// Read 不加入消费组，读分区里从 from（含）开始的最多 limit 条记录：先查分区的起止 offset，
// 再用一个只读这个分区的临时客户端读到 limit 条或者读到查询时的末尾为止。
func (c *conn) Read(ctx context.Context, topic string, partition int, from string, limit int) ([]mqueue.Record, error) {
	start := int64(0)
	if from != "" {
		var err error
		if start, err = parseOffset(from); err != nil {
			return nil, err
		}
	}
	starts, ends, err := c.bounds(ctx, topic)
	if err != nil {
		return nil, err
	}
	p := int32(partition)
	lo, ok := starts.Lookup(topic, p)
	hi, _ := ends.Lookup(topic, p)
	if !ok {
		return nil, fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	start = max(start, lo.Offset)
	if start >= hi.Offset {
		return nil, nil
	}
	cl, err := kgo.NewClient(append(slices.Clone(c.base),
		kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{topic: {p: kgo.NewOffset().At(start)}}),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), // 读之前刚好按保留时间删掉了，从最早一条开始
		kgo.KeepControlRecords(), // 事务的控制记录也占 offset，要看到它们才知道读到了末尾
	)...)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	return readRange(ctx, start, hi.Offset, limit, cl.PollRecords)
}

// readRange 从拉取结果收集可见记录，到达查询时的末尾或数量上限时返回。
func readRange(ctx context.Context, start, end int64, limit int, poll func(context.Context, int) kgo.Fetches) ([]mqueue.Record, error) {
	var out []mqueue.Record
	for next := start; next < end && len(out) < limit; {
		fs := poll(ctx, limit-len(out))
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var ferr error
		fs.EachError(func(_ string, _ int32, err error) { ferr = cmp.Or(ferr, err) })
		if ferr != nil {
			return nil, ferr
		}
		fs.EachRecord(func(r *kgo.Record) {
			next = max(next, r.Offset+1)
			if r.Offset < end && !r.Attrs.IsControl() && len(out) < limit {
				out = append(out, toRecord(r))
			}
		})
	}
	return out, nil
}

// CommitOffset 用管理接口给消费组 group 提交 offset（position 加 1），消费组里有成员在运行时 broker 会拒绝。
func (c *conn) CommitOffset(ctx context.Context, group, topic string, partition int, position string) error {
	off, err := parseOffset(position)
	if err != nil {
		return err
	}
	p := int32(partition)
	resp, err := c.adm.CommitOffsets(ctx, group, kadm.Offsets{topic: {p: {Topic: topic, Partition: p, At: off + 1, LeaderEpoch: -1}}})
	if err == nil {
		err = resp.Error()
	}
	return err
}

// Close 关闭发送、管理用的客户端。
func (c *conn) Close() error {
	c.cl.Close()
	return nil
}

// toRecord 把读到的 Kafka 记录转成 mqueue 的记录。
func toRecord(r *kgo.Record) mqueue.Record {
	rec := mqueue.Record{
		Topic:     r.Topic,
		Partition: int(r.Partition),
		Position:  formatOffset(r.Offset),
		Key:       string(r.Key),
		Value:     r.Value,
		Time:      r.Timestamp,
	}
	for _, h := range r.Headers {
		rec.Headers = append(rec.Headers, mqueue.Header{Key: h.Key, Value: h.Value})
	}
	return rec
}

// formatOffset 把 offset 转成位置。
func formatOffset(off int64) string { return strconv.FormatInt(off, 10) }

// parseOffset 把位置转回 offset。
func parseOffset(position string) (int64, error) {
	off, err := strconv.ParseInt(position, 10, 64)
	if err != nil || off < 0 {
		return 0, fmt.Errorf("invalid kafka position %q", position)
	}
	return off, nil
}

// kgoLogger 把 franz-go 的日志转给 slog。只转 warn 及以上：franz-go 的 info 日志记每次连接、加入消费组，太多。
type kgoLogger struct{ l *slog.Logger }

// Level 返回要记录的最低级别。
func (l kgoLogger) Level() kgo.LogLevel { return kgo.LogLevelWarn }

// Log 记一条日志，keyvals 是交替的 key 和值。
func (l kgoLogger) Log(level kgo.LogLevel, msg string, keyvals ...any) {
	lv := slog.LevelWarn
	if level == kgo.LogLevelError {
		lv = slog.LevelError
	}
	l.l.Log(context.Background(), lv, "kafka: "+msg, keyvals...)
}
