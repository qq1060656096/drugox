package mdb

import (
	"context"
	"errors"
	"sync"

	"gorm.io/gorm"
)

var (
	// ErrUnknownDriver 表示没有注册指定驱动。
	ErrUnknownDriver = errors.New("mdb: unknown driver")
	// ErrUseNotSupported 表示驱动不支持切库或派生指定库的连接串。
	ErrUseNotSupported = errors.New("mdb: use not supported")
)

// Driver 提供数据库方言，并负责按数据库规则校验和转义库名。
type Driver interface {
	// Dialector 创建 GORM 方言。初始化时要访问数据库的方言应随 ctx 停止，之后执行的 SQL 与 ctx 无关。
	Dialector(ctx context.Context, dsn string) gorm.Dialector
	// UseStatement 生成切库语句，不支持时返回 ErrUseNotSupported。
	UseStatement(database string) (string, error)
	// DSNWithDatabase 返回直连指定库的连接串，保留其他参数。
	DSNWithDatabase(dsn, database string) (string, error)
}

var drivers sync.Map

// Register 注册驱动，供驱动包的 init 调用。空名、空驱动或重名时 panic。
func Register(name string, d Driver) {
	if name == "" || d == nil {
		panic("mdb: driver name and driver are required")
	}
	if _, exists := drivers.LoadOrStore(name, d); exists {
		panic("mdb: duplicate driver " + name)
	}
}

func lookupDriver(name string) Driver {
	v, _ := drivers.Load(name)
	d, _ := v.(Driver)
	return d
}
