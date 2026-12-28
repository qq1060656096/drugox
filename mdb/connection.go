package mdb

import (
	"cmp"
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

// Connection 代表一个连接池，不记录当前库、请求或事务。
type Connection struct {
	cfg    ConnConfig
	driver Driver
	db     *gorm.DB
	pool   *sql.DB
	log    *slog.Logger
	sqlLog logger.Interface
}

func sqlLogger(l *slog.Logger) logger.Interface {
	return logger.NewSlogLogger(l, logger.Config{
		SlowThreshold:             200 * time.Millisecond,
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
	})
}

func (o *options) open(k key, cfg ConnConfig) (*Connection, error) {
	d := lookupDriver(cfg.Driver)
	log := o.log.With("group", k.group, "connection", k.name)
	sqlLog := sqlLogger(log)
	opts := &gorm.Config{Logger: sqlLog}
	for _, fn := range o.hooks {
		if fn != nil {
			fn(opts)
		}
	}
	db, openErr := gorm.Open(d.Dialector(cfg.DSN), opts)
	if db == nil {
		return nil, openErr
	}
	pool, poolErr := db.DB()
	if err := cmp.Or(openErr, poolErr); err != nil {
		// 插件可能在开池后失败，或让 GORM 无法从 Statement 取回原池。
		if pool != nil {
			return nil, errors.Join(err, pool.Close())
		}
		if closer, ok := db.ConnPool.(io.Closer); ok {
			err = errors.Join(err, closer.Close())
		}
		return nil, err
	}
	pool.SetMaxOpenConns(cfg.MaxOpenConns)
	if cfg.MaxIdleConns > 0 {
		pool.SetMaxIdleConns(cfg.MaxIdleConns)
	}
	pool.SetConnMaxLifetime(time.Duration(cfg.ConnMaxLifetime) * time.Second)
	pool.SetConnMaxIdleTime(time.Duration(cfg.ConnMaxIdleTime) * time.Second)
	return &Connection{cfg: cfg, driver: d, db: db, pool: pool, log: log, sqlLog: sqlLog}, nil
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
	if pinned.Logger == c.sqlLog {
		db.Logger = sqlLogger(c.log.With("database", name))
	}
	if err := db.Exec(stmt).Error; err != nil {
		return nil, err
	}
	return db, nil
}
