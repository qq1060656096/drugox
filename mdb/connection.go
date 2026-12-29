package mdb

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ErrInvalidConnection 表示切库需要来自本池的固定物理连接。
var ErrInvalidConnection = errors.New("mdb: expected a pinned connection from this pool")

// Connection 保存连接配置、驱动和 GORM 根句柄，不记录当前库、请求或事务。
type Connection struct {
	cfg      ConnConfig
	driver   Driver
	db       *gorm.DB
	declared bool   // 由 New 按配置打开，Ping 只检查这些连接
	fixed    bool   // 由 New 或 AddConn 显式登记，可在没有动态配置时使用
	revision uint64 // 登记时的版本号，后续不变
	users    int    // 受所属 Manager.mu 保护，包含正在检查该池的 Ping
}

// poolLogger 让切库会话能从默认日志器派生带库名的日志器。
type poolLogger struct {
	logger.Interface
	base *slog.Logger
}

func sqlLogger(l *slog.Logger) logger.Interface {
	return logger.NewSlogLogger(l, logger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
	})
}

// open 打开连接池并检查能否连上，ctx 结束时停止连接。
func (o *options) open(ctx context.Context, k key, cfg ConnConfig) (*Connection, error) {
	d := lookupDriver(cfg.Driver)
	log := o.log.With("group", k.group, "connection", k.name)
	opts := &gorm.Config{Logger: &poolLogger{sqlLogger(log), log}}
	for _, fn := range o.hooks {
		fn(opts)
	}
	// GORM 自带的检查不收 ctx，换成下面的 PingContext。
	ping := !opts.DisableAutomaticPing
	opts.DisableAutomaticPing = true
	db, openErr := gorm.Open(d.Dialector(ctx, cfg.DSN), opts)
	if db == nil {
		return nil, openErr
	}
	pool, poolErr := db.DB()
	if err := cmp.Or(openErr, poolErr); err != nil {
		return nil, errors.Join(err, closePool(db, pool))
	}
	if ping {
		if err := pool.PingContext(ctx); err != nil {
			return nil, errors.Join(err, pool.Close())
		}
	}
	pool.SetMaxOpenConns(cfg.MaxOpenConns)
	if cfg.MaxIdleConns > 0 {
		pool.SetMaxIdleConns(cfg.MaxIdleConns)
	}
	pool.SetConnMaxLifetime(time.Duration(cfg.ConnMaxLifetime) * time.Second)
	pool.SetConnMaxIdleTime(time.Duration(cfg.ConnMaxIdleTime) * time.Second)
	return &Connection{cfg: cfg, driver: d, db: db}, nil
}

func closePool(db *gorm.DB, pool *sql.DB) error {
	if pool != nil {
		return pool.Close()
	}
	// 插件可能让 GORM 无法从 Statement 取回池，尝试直接关闭配置中的池。
	if closer, ok := db.ConnPool.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

func closeDB(db *gorm.DB) error {
	pool, err := db.DB()
	return errors.Join(err, closePool(db, pool))
}

// DB 返回池上的原生 GORM 句柄，不占用物理连接。
func (c *Connection) DB() *gorm.DB { return c.db }

// WithDatabase 用已授权的库名派生独立配置，保留池参数，不开池、不建库。
func (c *Connection) WithDatabase(name string) (ConnConfig, error) {
	dsn, err := c.driver.DSNWithDatabase(c.cfg.DSN, name)
	if err != nil {
		return ConnConfig{}, err
	}
	cfg := c.cfg
	cfg.DSN = dsn
	return cfg, nil
}

// Use 在本池的 GORM Connection 回调中切到调用方已授权的库。
// 先切库再开事务。失败时立即退出回调，成功时只在回调内使用返回的会话。
func (c *Connection) Use(pinned *gorm.DB, name string) (*gorm.DB, error) {
	if c == nil || c.db == nil || pinned == nil || pinned.Config == nil || pinned.Statement == nil || pinned.DryRun {
		return nil, ErrInvalidConnection
	}
	raw, _ := pinned.Statement.ConnPool.(*sql.Conn)
	// 同一次 gorm.Open 派生的会话共享回调注册表，固定连接后仍可据此区分池。
	if raw == nil || pinned.Callback() != c.db.Callback() {
		return nil, ErrInvalidConnection
	}
	if pinned.Error != nil {
		return nil, pinned.Error
	}
	stmt, err := c.driver.UseStatement(name)
	if err != nil {
		return nil, err
	}
	db := pinned.Session(&gorm.Session{NewDB: true, Context: pinned.Statement.Context})
	// 默认写事务会从 Config 恢复连接。只修改新会话，避免后续读写退回池中。
	db.Config.ConnPool = raw
	if l, ok := pinned.Logger.(*poolLogger); ok && l == c.db.Logger {
		db.Logger = sqlLogger(l.base.With("database", name))
	}
	if err := db.Exec(stmt).Error; err != nil {
		return nil, err
	}
	return db, nil
}
