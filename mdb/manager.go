package mdb

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Option 是 New 的可选参数。
type Option func(*options)

type options struct {
	logger      *slog.Logger
	gormConfigs []func(*gorm.Config)
}

// WithLogger 设置 gorm 日志输出到的 logger（用 gorm 的 logger.NewSlogLogger 适配），
// 只记录 warn 及以上和超过 200ms 的慢查询，忽略 ErrRecordNotFound。
// 不设置或 l 为 nil 时用 slog.Default()。
//
// 每条日志带上 group（分组名）和 connection（连接名），Use 里的语句另带 database（库名）。
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		o.logger = l
	}
}

// WithGormConfig 在打开每个连接前修改它的 gorm 配置。
// 每个连接都有自己的 *gorm.Config，fn 对每个连接各调用一次；调用时 Logger 已经设置好，fn 可以覆盖它。
// 多次使用时按顺序调用。
func WithGormConfig(fn func(*gorm.Config)) Option {
	return func(o *options) {
		if fn != nil {
			o.gormConfigs = append(o.gormConfigs, fn)
		}
	}
}

// Manager 按"分组 → 连接"管理数据库连接池，可以并发使用。
type Manager struct {
	groups map[string]*group // 分组名 → 分组，New 之后不再变化
	conns  []*conn           // 所有连接，按分组名、连接名排序，Ping、Close 按这个顺序

	mu sync.RWMutex // 保护所有分组的 dbs，AddDatabase 会修改

	closeOnce sync.Once
	closeErr  error
}

// group 是一个分组。
type group struct {
	conns map[string]*conn // 连接名 → 连接，New 之后不再变化
	dbs   map[string]*conn // 库名 → 所在连接，即 Use 的白名单，受 Manager.mu 保护
}

// conn 是一个连接，对应一个连接池。
type conn struct {
	group      string
	name       string
	dsn        string
	driverName string
	driver     Driver
	db         *gorm.DB
	log        *slog.Logger     // 带着分组名、连接名的日志器
	sqlLog     logger.Interface // 打开连接时给的 gorm 日志器，Use 靠它判断有没有被 WithGormConfig 换掉
}

// path 返回连接的路径 <分组名>.<连接名>，用于错误信息。
func (c *conn) path() string {
	return c.group + "." + c.name
}

// New 校验配置，按分组名、连接名的顺序为每个连接打开一个连接池并设置池参数。
// 某个连接打开失败时，会关闭已打开的连接池再返回错误。
func New(cfg Config, opts ...Option) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	if o.logger == nil {
		o.logger = slog.Default()
	}

	m := &Manager{groups: make(map[string]*group, len(cfg))}
	for _, g := range slices.Sorted(maps.Keys(cfg)) {
		grp := &group{conns: make(map[string]*conn), dbs: make(map[string]*conn)}
		m.groups[g] = grp
		for _, name := range slices.Sorted(maps.Keys(cfg[g])) {
			cc := cfg[g][name]
			c, err := openConn(g, name, cc, &o)
			if err != nil {
				return nil, errors.Join(err, m.closeAll())
			}
			m.conns = append(m.conns, c)
			grp.conns[name] = c
			// Validate 已经保证同一分组内库名不重复
			for _, db := range cc.DBNames {
				grp.dbs[db] = c
			}
		}
	}
	return m, nil
}

// openConn 打开一个连接池并设置池参数。Validate 已经保证驱动已注册。
func openConn(g, name string, cc ConnConfig, o *options) (*conn, error) {
	d, _ := lookupDriver(cc.Driver)
	c := &conn{group: g, name: name, dsn: cc.DSN, driverName: cc.Driver, driver: d}
	c.log = o.logger.With(slog.String("group", g), slog.String("connection", name))
	c.sqlLog = newSQLLogger(c.log)

	gcfg := &gorm.Config{Logger: c.sqlLog}
	for _, fn := range o.gormConfigs {
		fn(gcfg)
	}
	db, err := gorm.Open(d.Dialector(cc.DSN), gcfg)
	if err != nil {
		// gorm.Open 失败时已经关闭了它打开的连接池
		return nil, fmt.Errorf("mdb: open %s: %w", c.path(), err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("mdb: open %s: %w", c.path(), err)
	}
	// 只设置配置了的参数，0 保持 database/sql 的默认值（SetMaxIdleConns(0) 会关掉空闲连接）
	if cc.MaxOpenConns > 0 {
		sqlDB.SetMaxOpenConns(cc.MaxOpenConns)
	}
	if cc.MaxIdleConns > 0 {
		sqlDB.SetMaxIdleConns(cc.MaxIdleConns)
	}
	if cc.ConnMaxLifetime > 0 {
		sqlDB.SetConnMaxLifetime(time.Duration(cc.ConnMaxLifetime) * time.Second)
	}
	if cc.ConnMaxIdleTime > 0 {
		sqlDB.SetConnMaxIdleTime(time.Duration(cc.ConnMaxIdleTime) * time.Second)
	}
	c.db = db
	return c, nil
}

// newSQLLogger 返回把 SQL 日志写到 l 的 gorm 日志器，记录哪些见 WithLogger。
func newSQLLogger(l *slog.Logger) logger.Interface {
	return logger.NewSlogLogger(l, logger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
	})
}

// Conn 返回分组 group 里名为 name 的连接池。
//
// 配了 db_names 的连接也可以取连接池，但池里的连接可能还停在上一次 Use 的库上，
// 只适合执行和库无关的语句，见包文档。
func (m *Manager) Conn(group, name string) (*gorm.DB, error) {
	c, err := m.lookupConn(group, name)
	if err != nil {
		return nil, err
	}
	return c.db, nil
}

// MustConn 同 Conn，出错时 panic，只在启动装配阶段使用。
func (m *Manager) MustConn(group, name string) *gorm.DB {
	db, err := m.Conn(group, name)
	if err != nil {
		panic(err)
	}
	return db
}

// Default 返回单库约定用的连接池：default 分组的 default 连接（配置里的 database.default.default），
// 等价于 Conn("default", "default")。没配这个分组或连接时返回 ErrGroupNotFound 或 ErrConnNotFound。
func (m *Manager) Default() (*gorm.DB, error) { return m.Conn("default", "default") }

// MustDefault 同 Default，出错时 panic，只在启动装配阶段使用。
func (m *Manager) MustDefault() *gorm.DB { return m.MustConn("default", "default") }

// Groups 返回排好序的分组名。
func (m *Manager) Groups() []string {
	return slices.Sorted(maps.Keys(m.groups))
}

// Conns 返回分组 group 里排好序的连接名。
func (m *Manager) Conns(group string) ([]string, error) {
	g, err := m.lookupGroup(group)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(g.conns)), nil
}

// Ping 逐个 ping 所有连接池，所有错误用 errors.Join 合并返回。
func (m *Manager) Ping(ctx context.Context) error {
	var errs []error
	for _, c := range m.conns {
		if err := ping(ctx, c.db); err != nil {
			errs = append(errs, fmt.Errorf("mdb: ping %s: %w", c.path(), err))
		}
	}
	return errors.Join(errs...)
}

// ping 取出 gorm DB 底层的 *sql.DB 执行 PingContext。
func ping(ctx context.Context, db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

// Close 关闭所有连接池，多次调用安全，之后的调用返回第一次的结果。
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.closeErr = m.closeAll()
	})
	return m.closeErr
}

// closeAll 按打开的相反顺序关闭已打开的连接池，汇总所有错误。
func (m *Manager) closeAll() error {
	var errs []error
	for _, c := range slices.Backward(m.conns) {
		sqlDB, err := c.db.DB()
		if err == nil {
			err = sqlDB.Close()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("mdb: close %s: %w", c.path(), err))
		}
	}
	return errors.Join(errs...)
}

// lookupGroup 按名字查找分组。
func (m *Manager) lookupGroup(name string) (*group, error) {
	g, ok := m.groups[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrGroupNotFound, name)
	}
	return g, nil
}

// lookupConn 按分组名、连接名查找连接。
func (m *Manager) lookupConn(group, name string) (*conn, error) {
	g, err := m.lookupGroup(group)
	if err != nil {
		return nil, err
	}
	c, ok := g.conns[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s.%s", ErrConnNotFound, group, name)
	}
	return c, nil
}
