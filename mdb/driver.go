package mdb

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"gorm.io/gorm"
)

// ErrUseNotSupported 表示驱动不支持在连接上切换库，这样的连接不能配 db_names，也不能 AddDatabase。
// 驱动的 UseStatement、DSNWithDatabase 返回它（可以包装）。
var ErrUseNotSupported = errors.New("mdb: use not supported")

// Driver 是数据库驱动，负责和具体数据库相关的部分。
// 驱动包在 init() 里用 Register 注册，配置里写 driver: <名字> 选用。
//
// "库"指 Use 能在一个连接上切换到的东西：MySQL、SQL Server 是库，PostgreSQL、Oracle 是 schema。
type Driver interface {
	// Dialector 根据 dsn 创建 gorm 的 Dialector，New 用它打开连接池。
	Dialector(dsn string) gorm.Dialector
	// DSNWithDatabase 返回直接连到库 database 的 DSN，给迁移等需要独立连接到某个库的场景使用。
	DSNWithDatabase(dsn, database string) (string, error)
	// UseStatement 返回切换到 database 的语句（如 MySQL 的 USE），必须负责转义库名。
	// 库不存在时，这条语句要执行失败。
	//
	// Validate 和 AddDatabase 也会调用它检查库名：返回 ErrUseNotSupported 表示驱动不支持切库，
	// 返回其他错误表示驱动不接受这个库名（如超过数据库的标识符长度）。
	UseStatement(database string) (string, error)
}

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Driver)
)

// Register 以 name 注册驱动，通常在驱动包的 init() 里调用。
// 名字重复或 d 为 nil 时 panic，同 database/sql.Register。
func Register(name string, d Driver) {
	driversMu.Lock()
	defer driversMu.Unlock()
	if d == nil {
		panic("mdb: Register driver is nil")
	}
	if _, dup := drivers[name]; dup {
		panic("mdb: Register called twice for driver " + name)
	}
	drivers[name] = d
}

// Drivers 返回排好序的已注册驱动名。
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	return slices.Sorted(maps.Keys(drivers))
}

// checkUse 用驱动生成一次切库语句，检查驱动支不支持切库、接不接受这个库名。
// 不支持时返回包装了 ErrUseNotSupported 的错误；不接受库名时返回包装了 ErrInvalidName 的错误。
func checkUse(d Driver, driverName, database string) error {
	_, err := d.UseStatement(database)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrUseNotSupported):
		return fmt.Errorf("%w by driver %q", ErrUseNotSupported, driverName)
	default:
		return fmt.Errorf("%w %q: %w", ErrInvalidName, database, err)
	}
}

// lookupDriver 按名字查找驱动。
func lookupDriver(name string) (Driver, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	d, ok := drivers[name]
	return d, ok
}
