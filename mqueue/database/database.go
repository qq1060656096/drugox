package database

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mqueue"
)

// Name 是本驱动注册的名字。
const Name = "database"

// Module 是建队列表的迁移文件名里写的模块名。
const Module = "mqueue"

// 默认参数。
const (
	defaultPollInterval      = 200 * time.Millisecond
	defaultHeartbeatInterval = time.Second
	defaultCleanupInterval   = time.Minute
)

// fetchSize 是 Claim.Next 一次从库里读的最多记录数。
const fetchSize = 100

// 一条 INSERT 语句最多写 insertBatch 条记录：每条 7 个参数，不超过 SQLite 老版本 999 个参数的限制，
// 也不超过 Oracle 的 INSERT ALL 一共 999 列的限制；
// key、内容和 header 加起来超过 insertBytes 时也换下一条语句，不让一条语句超过 MySQL 的 max_allowed_packet。
const (
	insertBatch = 100
	insertBytes = 1 << 20
)

func init() {
	mqueue.Register(Name, open)
}

//go:embed schema/*.sql
var schemaFiles embed.FS

// Schema 返回在 driver 上建队列表的 SQL（即本包 schema/<driver>.sql 的内容），driver 是 gorm 的 Dialector.Name()，
// 和 mdb 配置里的 driver 相同，如 sqlite、mysql、postgres、sqlserver、oracle。项目在队列所在的分组（连接参数的 group）里加一个迁移，模块写 Module，
// 把这段 SQL 写进去，用 migrate up 执行：
//
//	drugox migrate new mqueue create_mqueue_tables --group queue --driver sqlite
//
// 不支持的数据库返回错误。
func Schema(driver string) (string, error) {
	b, err := schemaFiles.ReadFile("schema/" + driver + ".sql")
	if err != nil {
		return "", fmt.Errorf("mqueue database driver does not support %s yet, only %s", driver, supported)
	}
	return string(b), nil
}

// options 是连接参数。
type options struct {
	// Group 是 mdb 的分组名，必填。建议给队列单独一个分组，SQLite 是单独一个文件。
	Group string `mapstructure:"group"`
	// Conn 是分组里的连接名，默认 default。
	Conn string `mapstructure:"conn"`
	// PollInterval 是检查有没有新消息的间隔，别的进程发送的消息最多晚这么久被读到。
	PollInterval time.Duration `mapstructure:"poll_interval"`
	// HeartbeatInterval 是消费组成员续期、检查分区分配的间隔，实际使用时不超过 session_timeout 的三分之一。
	HeartbeatInterval time.Duration `mapstructure:"heartbeat_interval"`
	// CleanupInterval 是按保留时间删除旧消息的间隔。
	CleanupInterval time.Duration `mapstructure:"cleanup_interval"`
}

// conn 是 database 驱动的连接。
type conn struct {
	db      *gorm.DB
	dialect dialect
	clock   clock
	opts    options
	topics  []mqueue.TopicSpec // 声明在这个连接上的 topic
	logger  *slog.Logger
	watch   *watcher
}

var _ mqueue.Conn = (*conn)(nil)

// open 按参数从 Env.DB 取数据库连接，检查数据库的设置。
func open(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
	o := options{
		Conn:              "default",
		PollInterval:      defaultPollInterval,
		HeartbeatInterval: defaultHeartbeatInterval,
		CleanupInterval:   defaultCleanupInterval,
	}
	if err := mqueue.DecodeOptions(cfg.Options, &o); err != nil {
		return nil, err
	}
	switch {
	case o.Group == "":
		return nil, errors.New("group is required")
	case o.Conn == "":
		return nil, errors.New("conn must not be empty")
	case o.PollInterval <= 0:
		return nil, errors.New("poll_interval must be positive")
	case o.HeartbeatInterval <= 0:
		return nil, errors.New("heartbeat_interval must be positive")
	case o.CleanupInterval <= 0:
		return nil, errors.New("cleanup_interval must be positive")
	case cfg.Env.DB == nil:
		return nil, errors.New("no database available, Env.DB is nil")
	}
	db, err := cfg.Env.DB(o.Group, o.Conn)
	if err != nil {
		return nil, err
	}
	d, err := checkDialect(db)
	if err != nil {
		return nil, fmt.Errorf("database %s.%s: %w", o.Group, o.Conn, err)
	}
	// 停止消费、分区交出去时会取消正在执行的查询，这是正常情况，不让 mdb 的 SQL 日志把它记成 error
	db = db.Session(&gorm.Session{Logger: quietCancel{db.Logger}})
	c := &conn{db: db, dialect: d, opts: o, topics: cfg.Topics, logger: cfg.Logger}
	c.clock.query = d.timeSQL()
	c.watch = newWatcher(c)
	return c, nil
}

// quietCancel 包装 gorm 的 logger，不记录因为 ctx 结束而失败的 SQL，其他错误和慢查询照常记录。
type quietCancel struct{ logger.Interface }

// LogMode 返回同样包装过的 logger。
func (q quietCancel) LogMode(level logger.LogLevel) logger.Interface {
	return quietCancel{q.Interface.LogMode(level)}
}

// Trace 在 ctx 已经结束时不记录这条 SQL 的错误。
func (q quietCancel) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if err != nil && ctx.Err() != nil {
		return
	}
	q.Interface.Trace(ctx, begin, fc, err)
}

// topicPartition 是一个分区。
type topicPartition struct {
	Topic string
	Part  int
}

// String 返回 topic/分区号，用于日志和错误信息。
func (tp topicPartition) String() string { return tp.Topic + "/" + strconv.Itoa(tp.Part) }

// header 是 headers 列里 JSON 的一项。
type header struct {
	K string `json:"k"`
	V []byte `json:"v"`
}

// encodeHeaders 把 header 编码成 JSON，没有 header 时返回 nil（存成 NULL）。
func encodeHeaders(hs []mqueue.Header) ([]byte, error) {
	if len(hs) == 0 {
		return nil, nil
	}
	out := make([]header, len(hs))
	for i, h := range hs {
		out[i] = header{K: h.Key, V: h.Value}
	}
	return json.Marshal(out)
}

// decodeHeaders 解码 headers 列。
func decodeHeaders(b []byte) ([]mqueue.Header, error) {
	if len(b) == 0 {
		return nil, nil
	}
	var in []header
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("decode headers: %w", err)
	}
	out := make([]mqueue.Header, len(in))
	for i, h := range in {
		out[i] = mqueue.Header{Key: h.K, Value: h.V}
	}
	return out, nil
}

// transaction 在一个事务里执行 fn。开事务用不会被取消的 ctx，fn 里的语句仍然用 ctx：ctx 取消时正在执行的语句中止，
// fn 返回错误后由 gorm 同步回滚，不让 database/sql 在 ctx 取消时另起 goroutine 回滚。go-mssqldb（到 v1.12.0）
// 在事务的 ctx 已经取消时回滚，不等服务器的响应读完就返回，连接回到连接池后，下一个用这个连接的语句会和还在读响应的
// goroutine 同时读写这个连接。
func (c *conn) transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return c.db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		return fn(tx.WithContext(ctx))
	}, c.dialect.txOptions()...)
}

// Publish 在一个事务里写入 records：按分区给 next_seq 加上条数，拿到一段连续的序号再插入记录。
// 分区不存在时整个事务回滚，一条都不写。写入成功后填好每条记录的位置（序号），唤醒本进程里等待新消息的分区。
// 改 next_seq 锁住了分区行，同一个分区的发送依次提交，序号小的先提交，消费者按序号读不会跳过还没提交的记录。
func (c *conn) Publish(ctx context.Context, records []mqueue.Record) error {
	return c.publishBatch(ctx, records, encodeHeaders)
}

// publishBatch 先编码整批 header，再开启分配序号和写入消息的事务。
func (c *conn) publishBatch(ctx context.Context, records []mqueue.Record, encode func([]mqueue.Header) ([]byte, error)) error {
	if len(records) == 0 {
		return nil
	}
	byPart := make(map[topicPartition][]int) // 分区 → records 的下标，保持原来的顺序
	for i, r := range records {
		tp := topicPartition{Topic: r.Topic, Part: r.Partition}
		byPart[tp] = append(byPart[tp], i)
	}
	parts := make([]topicPartition, 0, len(byPart))
	for tp := range byPart {
		parts = append(parts, tp)
	}
	slices.SortFunc(parts, compareTP) // 按固定顺序锁分区行，避免 MySQL、PostgreSQL 上两个发送互相等待

	seqs := make([]int64, len(records))
	headers := make([][]byte, len(records))
	for i, r := range records {
		h, err := encode(r.Headers)
		if err != nil {
			return err
		}
		headers[i] = h
	}
	err := c.transaction(ctx, func(tx *gorm.DB) error {
		for _, tp := range parts {
			idx := byPart[tp]
			// 先写：SQLite 的事务一开始就拿写锁，不会在读之后升级锁失败
			res := tx.Exec("UPDATE mqueue_partitions SET next_seq = next_seq + ? WHERE topic = ? AND part = ?", len(idx), tp.Topic, tp.Part)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("topic %s partition %d does not exist", tp.Topic, tp.Part)
			}
			var next int64
			if err := tx.Raw("SELECT next_seq FROM mqueue_partitions WHERE topic = ? AND part = ?", tp.Topic, tp.Part).Scan(&next).Error; err != nil {
				return err
			}
			first := next - int64(len(idx))
			for j, i := range idx {
				seqs[i] = first + int64(j)
			}
		}
		for start := 0; start < len(records); {
			end := insertEnd(records, headers, start)
			if err := insertRecords(tx, c.dialect, records, seqs, headers, start, end); err != nil {
				return err
			}
			start = end
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := range records {
		records[i].Position = formatPosition(seqs[i])
	}
	c.watch.notify()
	return nil
}

// formatPosition 把分区里的序号写成位置：十进制数字，和 Kafka 的 offset 写法一样。
func formatPosition(seq int64) string {
	return strconv.FormatInt(seq, 10)
}

// insertEnd 返回从 start 开始的一条 INSERT 写到哪里（不含）：最多 insertBatch 条，key、内容和 header
// 加起来不超过 insertBytes，至少一条。
func insertEnd(records []mqueue.Record, headers [][]byte, start int) int {
	end, size := start, 0
	for end < len(records) && end-start < insertBatch {
		size += len(records[end].Key) + len(records[end].Value) + len(headers[end])
		if end > start && size > insertBytes {
			break
		}
		end++
	}
	return end
}

// insertRecords 用一条 INSERT 写入 records[start:end]，seqs、headers 和 records 按下标对应。
func insertRecords(tx *gorm.DB, d dialect, records []mqueue.Record, seqs []int64, headers [][]byte, start, end int) error {
	var sb strings.Builder
	args := make([]any, 0, (end-start)*7)
	for i := start; i < end; i++ {
		if i > start {
			sb.WriteString(", ")
		}
		sb.WriteString("(?, ?, ?, ?, ?, ?, ?)")
		r := records[i]
		key := []byte(r.Key) // Go 将空字符串转成非 nil 的空切片，不会传入 NULL
		ts := r.Time
		if ts.IsZero() {
			ts = time.Now()
		}
		args = append(args, r.Topic, r.Partition, seqs[i], key, r.Value, headers[i], ts.UnixNano())
	}
	return tx.Exec(d.insert("mqueue_records", "topic, part, seq, msg_key, msg_value, headers, ts", sb.String()), args...).Error
}

// compareTP 按 topic、分区号排序。
func compareTP(a, b topicPartition) int {
	if c := strings.Compare(a.Topic, b.Topic); c != 0 {
		return c
	}
	return a.Part - b.Part
}

// checkTables 检查队列的表已经建好，没有时提示执行迁移。
func (c *conn) checkTables(ctx context.Context) error {
	ok, err := c.dialect.hasTable(c.db.WithContext(ctx), "mqueue_partitions")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("table mqueue_partitions does not exist, add a migration with the SQL of database.Schema to database group %s and run migrate up",
			c.opts.Group)
	}
	return nil
}

// Topics 按 mqueue_partitions 里的行数返回各 topic 的分区数，没有行的 topic 不存在。
func (c *conn) Topics(ctx context.Context, names []string) ([]mqueue.TopicStatus, error) {
	if err := c.checkTables(ctx); err != nil {
		return nil, err
	}
	counts, err := c.partitionCounts(ctx, names)
	if err != nil {
		return nil, err
	}
	out := make([]mqueue.TopicStatus, len(names))
	for i, name := range names {
		n := counts[name]
		out[i] = mqueue.TopicStatus{Name: name, Exists: n > 0, Partitions: n}
	}
	return out, nil
}

// partitionCounts 返回 names 里每个 topic 的分区数，不存在的 topic 不在结果里。
func (c *conn) partitionCounts(ctx context.Context, names []string) (map[string]int, error) {
	counts := make(map[string]int, len(names))
	if len(names) == 0 {
		return counts, nil
	}
	var rows []struct {
		Topic string
		N     int
	}
	err := c.db.WithContext(ctx).
		Raw("SELECT topic, COUNT(*) AS n FROM mqueue_partitions WHERE topic IN ? GROUP BY topic", names).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.Topic] = r.N
	}
	return counts, nil
}

// CreateTopics 给还不存在的 topic 插入分区行。已经存在的 topic 跳过，分区数不一致时也不改，由 CheckTopics 报告。
func (c *conn) CreateTopics(ctx context.Context, specs []mqueue.TopicSpec) error {
	if err := c.checkTables(ctx); err != nil {
		return err
	}
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
	}
	counts, err := c.partitionCounts(ctx, names)
	if err != nil {
		return err
	}
	for _, s := range specs {
		if counts[s.Name] > 0 {
			continue
		}
		var sb strings.Builder
		args := make([]any, 0, s.Partitions*2)
		for p := range s.Partitions {
			if p > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString("(?, ?, 0)")
			args = append(args, s.Name, p)
		}
		// 和别的进程同时建时不报错
		q := c.dialect.insertIgnore("mqueue_partitions", "topic, part, next_seq", "topic, part", sb.String())
		if err := c.db.WithContext(ctx).Exec(q, args...).Error; err != nil {
			return fmt.Errorf("create topic %s: %w", s.Name, err)
		}
	}
	return nil
}

// Lag 返回消费组在各分区上的积压：分区的 next_seq 减去提交的位置；没有提交过时从分区里最早的一条算起。
func (c *conn) Lag(ctx context.Context, group string, topics []string) ([]mqueue.PartitionLag, error) {
	db := c.db.WithContext(ctx)
	var parts []struct {
		Topic   string
		Part    int
		NextSeq int64
	}
	err := db.Raw("SELECT topic, part, next_seq FROM mqueue_partitions WHERE topic IN ? ORDER BY topic, part", topics).Scan(&parts).Error
	if err != nil {
		return nil, err
	}
	var offsets []struct {
		Topic   string
		Part    int
		NextSeq int64
	}
	err = db.Raw("SELECT topic, part, next_seq FROM mqueue_offsets WHERE group_id = ? AND topic IN ?", group, topics).Scan(&offsets).Error
	if err != nil {
		return nil, err
	}
	committed := make(map[topicPartition]int64, len(offsets))
	for _, o := range offsets {
		committed[topicPartition{Topic: o.Topic, Part: o.Part}] = o.NextSeq
	}
	out := make([]mqueue.PartitionLag, len(parts))
	for i, p := range parts {
		tp := topicPartition{Topic: p.Topic, Part: p.Part}
		low, err := c.lowSeq(ctx, tp, p.NextSeq)
		if err != nil {
			return nil, err
		}
		l := mqueue.PartitionLag{Topic: p.Topic, Partition: p.Part}
		from := low
		if next, ok := committed[tp]; ok {
			l.Committed = strconv.FormatInt(next-1, 10)
			from = max(from, next)
		}
		l.Lag = max(p.NextSeq-from, 0)
		out[i] = l
	}
	return out, nil
}

// lowSeq 返回分区里还保留着的最早一条的序号，分区是空的时返回 next。
func (c *conn) lowSeq(ctx context.Context, tp topicPartition, next int64) (int64, error) {
	var low *int64
	err := c.db.WithContext(ctx).
		Raw("SELECT MIN(seq) FROM mqueue_records WHERE topic = ? AND part = ?", tp.Topic, tp.Part).
		Scan(&low).Error
	if err != nil {
		return 0, err
	}
	if low == nil {
		return next, nil
	}
	return *low, nil
}

// Close 不关闭数据库连接，它属于 mdb。
func (c *conn) Close() error { return nil }
