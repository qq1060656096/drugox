package kafka

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/qq1060656096/drugox/mqueue"
)

// topicReadyInterval 是 CreateTopic 建完 topic 后检查各分区是否已经有 leader 的间隔。
const topicReadyInterval = 100 * time.Millisecond

// coordinatorTimeout 是最多等多久消费组的协调者就绪，coordinatorInterval 是两次重试的间隔，见 fetchCommitted。
const (
	coordinatorTimeout  = 30 * time.Second
	coordinatorInterval = 200 * time.Millisecond
)

// retentionConfig 是 topic 的保留时间在 Kafka 里的配置名，单位毫秒，-1 表示永久保留。
const retentionConfig = "retention.ms"

// Topics 实现 mqueue.Conn：用元数据请求查 topic 是否存在、有几个分区，再读它们的 retention.ms。
// 读不到配置（如账号没有 DescribeConfigs 的权限）时保留时间是 mqueue.RetentionUnknown。
func (c *conn) Topics(ctx context.Context, names []string) ([]mqueue.TopicStatus, error) {
	if len(names) == 0 {
		return nil, nil
	}
	parts, err := c.describe(ctx, names)
	if err != nil {
		return nil, err
	}
	retentions, err := c.retentions(ctx, slices.Sorted(maps.Keys(parts)))
	if err != nil {
		return nil, err
	}
	out := make([]mqueue.TopicStatus, len(names))
	for i, name := range names {
		out[i].Name = name
		if n, ok := parts[name]; ok {
			out[i].Exists, out[i].Partitions, out[i].Retention = true, n, retentions[name]
		}
	}
	return out, nil
}

// describe 直接向 broker 查 names 的元数据，返回 topic 名 → 分区数，不存在的 topic 不在结果里。
// 不用客户端缓存的元数据（可能是 5 秒前的），刚建、刚删的 topic 也查得准；查到的结果会更新缓存，
// 之后 kadm 的接口（它们用缓存）看到的是同一份。不会触发 broker 自动建 topic。
func (c *conn) describe(ctx context.Context, names []string) (map[string]int, error) {
	md, err := topicMetadata(ctx, c.adm, names...)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(names))
	for _, name := range names {
		t, ok := md[name]
		err := kerr.ErrorForCode(t.ErrorCode)
		switch {
		case !ok || errors.Is(err, kerr.UnknownTopicOrPartition):
		case err != nil:
			return nil, fmt.Errorf("topic %s: %w", name, err)
		default:
			out[name] = len(t.Partitions)
		}
	}
	return out, nil
}

// requireTopics 确认 names 在 broker 里都存在，返回 topic 名 → 分区数；有不存在的返回包装 mqueue.ErrTopicNotFound 的错误。
func (c *conn) requireTopics(ctx context.Context, names []string) (map[string]int, error) {
	parts, err := c.describe(ctx, names)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if _, ok := parts[name]; !ok {
			return nil, fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, name)
		}
	}
	return parts, nil
}

// topicMetadata 直接向 broker 发元数据请求，返回 topic 名 → 元数据，names 为空时查所有 topic。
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

// retentions 返回 names（都存在）的保留时间，读不到的是 mqueue.RetentionUnknown。只有 ctx 结束时返回错误。
func (c *conn) retentions(ctx context.Context, names []string) (map[string]time.Duration, error) {
	out := make(map[string]time.Duration, len(names))
	for _, name := range names {
		out[name] = mqueue.RetentionUnknown
	}
	if len(names) == 0 {
		return out, nil
	}
	rcs, err := c.kadm.DescribeTopicConfigs(ctx, names...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return out, nil // 读不到配置不算错，保留时间显示成 unknown
	}
	for _, rc := range rcs {
		if rc.Err != nil {
			continue
		}
		for _, cfg := range rc.Configs {
			if cfg.Key == retentionConfig && cfg.Value != nil {
				if d, ok := parseRetention(*cfg.Value); ok {
					out[rc.Name] = d
				}
			}
		}
	}
	return out, nil
}

// parseRetention 把 retention.ms 的值转成保留时间：负数（Kafka 用 -1）是永久保留，记作 0。
// Kafka 的 0 表示立即可以删，这里 0 已经表示永久保留，记作 1 毫秒。
func parseRetention(value string) (time.Duration, bool) {
	ms, err := strconv.ParseInt(value, 10, 64)
	switch {
	case err != nil:
		return 0, false
	case ms < 0:
		return 0, true
	case ms == 0:
		return time.Millisecond, true
	case ms > math.MaxInt64/int64(time.Millisecond):
		return math.MaxInt64, true
	}
	return time.Duration(ms) * time.Millisecond, true
}

// formatRetention 把保留时间转成 retention.ms 的值：0（永久保留）写成 -1，不足 1 毫秒的按 1 毫秒。
func formatRetention(d time.Duration) string {
	if d <= 0 {
		return "-1"
	}
	return strconv.FormatInt(max(d.Milliseconds(), 1), 10)
}

// CreateTopic 实现 mqueue.Conn：topic 已经存在时不发建 topic 的请求（账号没有建 topic 的权限也不报错），返回 false；
// 不存在时按 spec 的分区数和保留时间建，副本数用 broker 的默认值（要求 Kafka 2.4 及以上），等各分区都有了 leader 再返回，
// 之后马上发送不会报 topic 不存在。
func (c *conn) CreateTopic(ctx context.Context, spec mqueue.TopicSpec) (bool, error) {
	parts, err := c.describe(ctx, []string{spec.Name})
	if err != nil {
		return false, err
	}
	if _, ok := parts[spec.Name]; ok {
		return false, nil
	}
	retention := formatRetention(spec.Retention)
	created := true
	_, err = c.kadm.CreateTopic(ctx, int32(spec.Partitions), -1, map[string]*string{retentionConfig: &retention}, spec.Name)
	switch {
	case errors.Is(err, kerr.TopicAlreadyExists): // 刚好被别人建出来了
		created = false
	case err != nil:
		return false, err
	}
	if err := c.waitForLeaders(ctx, spec.Name); err != nil {
		return false, err
	}
	return created, nil
}

// waitForLeaders 等 topic name 的每个分区都有了 leader。
func (c *conn) waitForLeaders(ctx context.Context, name string) error {
	for {
		md, err := topicMetadata(ctx, c.adm, name)
		if err != nil {
			return err
		}
		if t, ok := md[name]; ok && t.ErrorCode == 0 && len(t.Partitions) > 0 &&
			!slices.ContainsFunc(t.Partitions, func(p kmsg.MetadataResponseTopicPartition) bool { return p.ErrorCode != 0 || p.Leader < 0 }) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(topicReadyInterval):
		}
	}
}

// InitOffsets 实现 mqueue.Conn：用管理接口给消费组 group 在还没有提交过位置的分区上提交一个位置，
// earliest 是分区的起始 offset，latest 是这一刻的末尾。
//
// 消费组里有成员在运行时什么都不提交，返回 0：broker 不接受组外对运行中的消费组提交位置，这些分区由运行着的成员
// 按 auto_offset_reset 定，它们处理完第一条消息就会提交。所以对运行中的消费组重复执行不报错。
// 没有成员的消费组提交的位置只保留 broker 的 offsets.retention.minutes（默认 7 天）。
func (c *conn) InitOffsets(ctx context.Context, group string, topics []string, reset mqueue.OffsetReset) (int, error) {
	topics = slices.Compact(slices.Sorted(slices.Values(topics)))
	if len(topics) == 0 {
		return 0, nil
	}
	if _, err := c.requireTopics(ctx, topics); err != nil {
		return 0, err
	}
	committed, err := c.fetchCommitted(ctx, group, topics)
	if err != nil {
		return 0, err
	}
	type topicPartition struct {
		topic     string
		partition int32
	}
	var missing []topicPartition
	committed.Each(func(o kadm.OffsetResponse) {
		if o.At < 0 {
			missing = append(missing, topicPartition{o.Topic, o.Partition})
		}
	})
	if len(missing) == 0 {
		return 0, nil
	}
	running, err := c.groupRunning(ctx, group)
	if err != nil {
		return 0, err
	}
	if running {
		return 0, nil
	}
	list := c.kadm.ListStartOffsets
	if reset == mqueue.OffsetLatest {
		list = c.kadm.ListEndOffsets
	}
	listed, err := list(ctx, topics...)
	if err == nil {
		err = listed.Error()
	}
	if err != nil {
		return 0, fmt.Errorf("list offsets: %w", err)
	}
	offsets := make(kadm.Offsets)
	for _, tp := range missing {
		lo, ok := listed.Lookup(tp.topic, tp.partition)
		if !ok {
			return 0, fmt.Errorf("no offset listed for topic %s partition %d", tp.topic, tp.partition)
		}
		offsets.AddOffset(tp.topic, tp.partition, lo.Offset, -1)
	}
	resp, err := c.kadm.CommitOffsets(ctx, group, offsets)
	if err == nil {
		err = resp.Error()
	}
	if err != nil {
		return 0, fmt.Errorf("commit offsets: %w", err)
	}
	return len(missing), nil
}

// fetchCommitted 返回消费组 group 在 topics 各分区上提交过的位置。
//
// 新集群上第一次用到消费组时，broker 才开始建 __consumer_offsets，这时查位置返回 COORDINATOR_NOT_AVAILABLE；
// 协调者换了 broker、正在加载时也有类似的错误。franz-go 对这个请求不重试，这里每隔 coordinatorInterval 再查一次，
// 最多等 coordinatorTimeout，过了返回最后一次的错误。
func (c *conn) fetchCommitted(ctx context.Context, group string, topics []string) (kadm.OffsetResponses, error) {
	deadline := time.Now().Add(coordinatorTimeout)
	for {
		committed, err := c.kadm.FetchOffsetsForTopics(ctx, group, topics...)
		if err == nil {
			return committed, nil
		}
		err = fmt.Errorf("fetch committed offsets: %w", err)
		if !coordinatorNotReady(err) || time.Now().After(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(coordinatorInterval):
		}
	}
}

// coordinatorNotReady 报告 err 是不是因为消费组的协调者还没就绪，过一会儿再试就好。
func coordinatorNotReady(err error) bool {
	return errors.Is(err, kerr.CoordinatorNotAvailable) || errors.Is(err, kerr.CoordinatorLoadInProgress) || errors.Is(err, kerr.NotCoordinator)
}

// groupRunning 报告消费组 group 现在有没有成员。还不存在的消费组（状态是 Dead）没有成员。
func (c *conn) groupRunning(ctx context.Context, group string) (bool, error) {
	described, err := c.kadm.DescribeGroups(ctx, group)
	if err != nil {
		return false, fmt.Errorf("describe group: %w", err)
	}
	g, ok := described[group]
	if !ok {
		return false, nil
	}
	if g.Err != nil {
		if errors.Is(g.Err, kerr.GroupIDNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("describe group: %w", g.Err)
	}
	return len(g.Members) > 0 || (g.State != "" && g.State != "Empty" && g.State != "Dead"), nil
}

// Lag 实现 mqueue.Conn：用消费组提交的 offset 和各分区的起止 offset 算积压。没有提交过的分区从还保留着的最早一条算起；
// 提交的位置之前的记录已经按保留时间删掉时，也从最早一条算起。
func (c *conn) Lag(ctx context.Context, group string, topics []string) ([]mqueue.PartitionLag, error) {
	topics = slices.Compact(slices.Sorted(slices.Values(topics)))
	if len(topics) == 0 {
		return nil, nil
	}
	if _, err := c.requireTopics(ctx, topics); err != nil {
		return nil, err
	}
	committed, err := c.fetchCommitted(ctx, group, topics)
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
			l := mqueue.PartitionLag{Topic: t, Partition: int(p), Committed: -1}
			from := starts[t][p].Offset
			if o, ok := committed.Lookup(t, p); ok && o.At >= 0 {
				l.Committed = o.At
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
	if starts, err = c.kadm.ListStartOffsets(ctx, topics...); err == nil {
		err = starts.Error()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("list start offsets: %w", err)
	}
	if ends, err = c.kadm.ListEndOffsets(ctx, topics...); err == nil {
		err = ends.Error()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("list end offsets: %w", err)
	}
	return starts, ends, nil
}

// Read 实现 mqueue.Conn：先查分区的起止 offset，再用一个只读这个分区的临时客户端读到 limit 条或者读到查询时的末尾为止。
func (c *conn) Read(ctx context.Context, topic string, partition int, from int64, limit int) ([]mqueue.Record, error) {
	if _, err := c.requireTopics(ctx, []string{topic}); err != nil {
		return nil, err
	}
	starts, ends, err := c.bounds(ctx, topic)
	if err != nil {
		return nil, err
	}
	p := int32(partition)
	lo, ok := starts.Lookup(topic, p)
	hi, _ := ends.Lookup(topic, p)
	if !ok || partition < 0 {
		return nil, fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	start := max(from, lo.Offset)
	if start >= hi.Offset || limit <= 0 {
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

// readRange 从拉取结果收集可见的记录，到达查询时的末尾或数量上限时返回。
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

// CommitOffset 实现 mqueue.Conn：用管理接口给消费组 group 提交 offset next。消费组里有成员在运行时 broker 会拒绝，
// 所以只用于死信消费组。
func (c *conn) CommitOffset(ctx context.Context, group, topic string, partition int, next int64) error {
	if next < 0 || partition < 0 {
		return fmt.Errorf("invalid offset %d for topic %s partition %d", next, topic, partition)
	}
	offsets := make(kadm.Offsets)
	offsets.AddOffset(topic, int32(partition), next, -1)
	resp, err := c.kadm.CommitOffsets(ctx, group, offsets)
	if err == nil {
		err = resp.Error()
	}
	return err
}

// toRecord 把读到的 Kafka 记录转成 mqueue 的记录。
func toRecord(r *kgo.Record) mqueue.Record {
	rec := mqueue.Record{
		Topic:     r.Topic,
		Partition: int(r.Partition),
		Offset:    r.Offset,
		Key:       string(r.Key),
		Value:     r.Value,
		Time:      r.Timestamp,
	}
	for _, h := range r.Headers {
		rec.Headers = append(rec.Headers, mqueue.Header{Key: h.Key, Value: h.Value})
	}
	return rec
}
