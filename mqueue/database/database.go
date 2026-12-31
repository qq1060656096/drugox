package database

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mqueue"
)

// Name 是本驱动注册的名字，即 connection 块里 driver 的值。
const Name = "database"

// Module 是建队列表的迁移文件名里写的模块名。
const Module = "mqueue"

const (
	// MaxTopicNameLen 是数据库连接上 topic 名的最大长度，和 Kafka 的一样。
	MaxTopicNameLen = 249
	// MaxGroupIDLen 是数据库连接上消费组 ID 的最大长度：SQL Server 的主键最长 900 字节，消费组 ID 和 topic 名都在主键里。
	MaxGroupIDLen = 128
)

// cleanupInterval 是按保留时间删除旧消息的间隔。
const cleanupInterval = time.Minute

const (
	// statementTimeout 是消费者续期、轮询、取消息、提交位置时一次最多等数据库多久，过了记日志、换一个连接再试；
	// 续期的间隔更短时用续期的间隔，但至少 minStatementTimeout。
	statementTimeout    = 5 * time.Second
	minStatementTimeout = time.Second
	// cleanupTimeout 是删除过期消息时一批最多等多久。
	cleanupTimeout = 30 * time.Second
	// abandonAfter 是 ctx 结束后再等驱动多久，还不返回就不等了，见 await。
	abandonAfter = 2 * time.Second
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
	mqueue.Register(Name, driver{})
}

//go:embed schema/*.sql
var schemaFiles embed.FS

// Schema 返回在 driver 上建队列表的 SQL（即本包 schema/<driver>.sql 的内容），driver 是 gorm 的 Dialector.Name()，
// 和 mdb 配置里的 driver 相同：sqlite、mysql、postgres、sqlserver、oracle。项目在队列所在的分组
// （连接参数的 database_group）里加一个迁移，模块写 Module，把这段 SQL 写进去，用 migrate up 执行：
//
//	drugox migrate new mqueue create_mqueue_tables --group default --driver sqlite
//
// 不支持的数据库返回错误。
func Schema(driver string) (string, error) {
	b, err := schemaFiles.ReadFile("schema/" + driver + ".sql")
	if err != nil {
		return "", fmt.Errorf("mqueue database driver does not support %s, only %s", driver, supported)
	}
	return string(b), nil
}

// options 是连接参数，都必填，用指针字段区分没写和零值。
type options struct {
	// Group 是 database 段的分组名。
	Group *string `mapstructure:"database_group"`
	// Connection 是分组里的库名。
	Connection *string `mapstructure:"database_connection"`
	// PollInterval 是多久看一次有没有新消息，别的进程发送的消息最多晚这么久被读到。
	PollInterval *time.Duration `mapstructure:"poll_interval"`
}

// decodeOptions 解码并校验连接参数，每条错误以项名开头。
func decodeOptions(raw map[string]any) (options, error) {
	var o options
	decodeErr := mqueue.DecodeOptions(raw, &o)
	var errs []error
	if o.Group == nil || *o.Group == "" {
		errs = append(errs, errors.New("database_group: required"))
	}
	if o.Connection == nil || *o.Connection == "" {
		errs = append(errs, errors.New("database_connection: required"))
	}
	switch {
	case o.PollInterval == nil && raw["poll_interval"] != nil: // 写了但解码不了，原因在 decodeErr 里
	case o.PollInterval == nil:
		errs = append(errs, errors.New("poll_interval: required"))
	case *o.PollInterval <= 0:
		errs = append(errs, errors.New("poll_interval: must be positive"))
	}
	return o, errors.Join(append(errs, decodeErr)...)
}

// driver 实现 mqueue.Driver。
type driver struct{}

var _ mqueue.Driver = driver{}

// ValidateConnection 校验 database_group、database_connection、poll_interval，不连数据库。
func (driver) ValidateConnection(options map[string]any) error {
	_, err := decodeOptions(options)
	return err
}

// ValidateProducer 校验生产者：数据库连接上生产者没有自己的参数，写了 acks 之类的项就是不支持的项。
func (driver) ValidateProducer(options map[string]any) error {
	return mqueue.DecodeOptions(options, &struct{}{})
}

// ValidateTopic 校验 topic 名：只有字母、数字、'.'、'_'、'-'，最长 MaxTopicNameLen。
func (driver) ValidateTopic(name string) error { return validateName(name, MaxTopicNameLen) }

// ValidateGroup 校验消费组 ID：只有字母、数字、'.'、'_'、'-'，最长 MaxGroupIDLen。
func (driver) ValidateGroup(id string) error { return validateName(id, MaxGroupIDLen) }

// validateName 是数据库连接对名字的限制：字符和 Kafka 的 topic 名一样，换后端时名字不用改；名字会拼进打印给 DBA 的 SQL，
// 这些字符不需要转义。长度不超过名字列的宽度。
func validateName(name string, maxLen int) error {
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return fmt.Errorf("invalid name %q, the database backend allows only letters, digits, '.', '_' and '-'", name)
		}
	}
	if len(name) > maxLen {
		return fmt.Errorf("name %q is %d characters long, the database backend allows at most %d", name, len(name), maxLen)
	}
	return nil
}

// Open 按参数从 Env.DB 取数据库连接。不连数据库：SQLite 的设置在这里检查（只读本地文件），
// 其他数据库的设置和队列的表在第一次用到时检查，见 conn.ready。
func (driver) Open(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
	o, err := decodeOptions(cfg.Options)
	if err != nil {
		return nil, err
	}
	group, name := *o.Group, *o.Connection
	if cfg.Env.DB == nil {
		return nil, fmt.Errorf("database %s.%s: the database section is not configured", group, name)
	}
	connection, err := cfg.Env.DB(group, name)
	if err != nil {
		return nil, fmt.Errorf("database %s.%s: %w", group, name, err)
	}
	db := connection.DB()
	d := dialect(db.Dialector.Name())
	switch d {
	case sqlite:
		if err := checkSQLite(db); err != nil {
			return nil, fmt.Errorf("database %s.%s: %w", group, name, err)
		}
	case mysql, postgres, sqlserver, oracle:
	default:
		return nil, fmt.Errorf("database %s.%s: %s is not supported, only %s", group, name, d, supported)
	}
	// 停止消费、分区交出去时会取消正在执行的查询，这是正常情况，不让 mdb 的 SQL 日志把它记成 error
	db = db.Session(&gorm.Session{Logger: quietCancel{db.Logger}})
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	c := &conn{
		db:              db,
		dialect:         d,
		queue:           cfg.Name,
		group:           group,
		name:            name,
		pollInterval:    *o.PollInterval,
		cleanupInterval: cleanupInterval,
		timeout:         statementTimeout,
		topics:          cfg.Topics,
		logger:          log,
	}
	if d == sqlite {
		// SQLite 同时只有一个写者，先排队再读分区，避免大量发送占满连接池、阻塞消费和续租。
		c.writer = make(chan struct{}, 1)
	}
	c.clock.query = d.timeSQL()
	c.watch = newWatcher(c)
	return c, nil
}

// MissingTablesError 表示连接用的库里没有队列的表：建表的迁移还没有执行，或者这个库的分组里没有这个迁移。
type MissingTablesError struct {
	// Connection 是队列的连接名。
	Connection string
	// Group、Database 是连接用的库：database 段的分组和分组里的库。
	Group, Database string
	// Driver 是库的种类，如 sqlite，也是 Schema 的参数。
	Driver string
}

// Error 说明是哪个库，提示先执行迁移，以及建表的迁移放在哪个分组、内容从哪里来。
func (e *MissingTablesError) Error() string {
	return fmt.Sprintf("database %s.%s: table mqueue_partitions does not exist, run migrate up first: the tables of the queue are created by a migration "+
		"in database group %s with the SQL of mqueue/database.Schema(%q)", e.Group, e.Database, e.Group, e.Driver)
}

// conn 是 database 驱动的连接。
type conn struct {
	db              *gorm.DB
	dialect         dialect
	queue           string // 队列的连接名，用在错误信息里
	group, name     string // database 段的分组名、库名，用在错误信息里
	pollInterval    time.Duration
	cleanupInterval time.Duration
	timeout         time.Duration      // 见 statementTimeout
	topics          []mqueue.TopicSpec // 声明在这个连接上的 topic
	logger          *slog.Logger
	clock           clock
	watch           *watcher
	next            atomic.Uint64 // 没有 key 的记录轮流写入的分区计数

	writer  chan struct{} // 仅 SQLite 使用，控制同一连接的并发发送
	readyMu sync.Mutex
	isReady bool // 设置和表都检查过了
}

var (
	_ mqueue.Conn       = (*conn)(nil)
	_ mqueue.SQLPrinter = (*conn)(nil)
)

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

// ready 在每个要连数据库的操作开头调用：第一次检查数据库的设置（SQLite 的在 Open 时查过了）和队列的表在不在，
// 都通过之后不再检查。设置不满足时返回说明怎么改的错误；表不在时提示先执行迁移。
func (c *conn) ready(ctx context.Context) error {
	c.readyMu.Lock()
	defer c.readyMu.Unlock()
	if c.isReady {
		return nil
	}
	db := c.db.WithContext(ctx)
	if err := c.dialect.checkSettings(db); err != nil {
		return fmt.Errorf("database %s.%s: %w", c.group, c.name, err)
	}
	ok, err := c.dialect.hasTable(db, "mqueue_partitions")
	if err != nil {
		return fmt.Errorf("database %s.%s: %w", c.group, c.name, err)
	}
	if !ok {
		return &MissingTablesError{Connection: c.queue, Group: c.group, Database: c.name, Driver: string(c.dialect)}
	}
	c.isReady = true
	return nil
}

// topicPartition 是一个分区。
type topicPartition struct {
	Topic string
	Part  int
}

// String 返回 topic/分区号，用于日志和错误信息。
func (tp topicPartition) String() string { return tp.Topic + "/" + strconv.Itoa(tp.Part) }

// compareTP 按 topic、分区号排序。
func compareTP(a, b topicPartition) int {
	if c := strings.Compare(a.Topic, b.Topic); c != 0 {
		return c
	}
	return a.Part - b.Part
}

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
// goroutine 同时读写这个连接。fn 里只能用 tx：连接池只有一个连接时（SQLite 常这样配），再用 c.db 会一直等这个事务。
//
// 数据库不应答时开事务、提交、回滚都可能不返回，所以用 await 执行：ctx 结束后过一会儿就不等了，事务可能已经提交。
// fn 在另一个 goroutine 里执行，返回错误时不能再用它改过的变量。
func (c *conn) transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	txCtx := context.WithoutCancel(ctx)
	if c.dialect != sqlserver {
		// 不等了以后取消事务的 ctx，让卡在开事务上的驱动返回、放掉连接。go-mssqldb 这时取消了也不返回，反而会碰到上面说的问题
		var cancel context.CancelFunc
		txCtx, cancel = context.WithCancel(txCtx)
		defer cancel()
	}
	_, err := await(ctx, func() (any, error) {
		return nil, c.db.WithContext(txCtx).Transaction(func(tx *gorm.DB) error {
			return fn(tx.WithContext(ctx))
		}, c.dialect.txOptions()...)
	})
	return err
}

// bounded 执行 op，最多等 timeout，见 boundedQuery。
func bounded(ctx context.Context, timeout time.Duration, op func(ctx context.Context) error) error {
	_, err := boundedQuery(ctx, timeout, func(ctx context.Context) (any, error) { return nil, op(ctx) })
	return err
}

// boundedQuery 执行 op，返回它的结果，最多等 timeout。连接还在、数据库不应答时，没有时间限制的语句会一直等下去：
// 不出错，也没有日志。op 在另一个 goroutine 里执行，结果都从返回值取，不能改别处的变量，见 await。
func boundedQuery[T any](ctx context.Context, timeout time.Duration, op func(ctx context.Context) (T, error)) (T, error) {
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v, err := await(tctx, func() (T, error) { return op(tctx) })
	if err != nil && ctx.Err() == nil && tctx.Err() != nil {
		err = fmt.Errorf("no response from the database within %s: %w", timeout, err)
	}
	return v, err
}

// await 执行 op，ctx 结束后最多再等 abandonAfter 就返回 ctx.Err()。驱动一般在 ctx 结束时马上返回，但数据库不应答时，
// go-mssqldb 一直等服务器确认取消，MySQL 的 COMMIT、ROLLBACK 不看 ctx。不等了的 op 留在它的 goroutine 里，
// 占着一个连接，直到这个连接断开。
func await[T any](ctx context.Context, op func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := op()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
	}
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(abandonAfter):
		var zero T
		return zero, ctx.Err()
	}
}

// Close 停止轮询和清理，不关闭数据库连接：它属于 mdb。
func (c *conn) Close() error {
	c.watch.close()
	return nil
}
