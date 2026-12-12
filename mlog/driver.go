package mlog

import (
	"io"
	"log/slog"
	"maps"
	"slices"
	"sync"
)

// Factory 根据一个输出的配置创建 slog.Handler；closer 可以为 nil。
// opts 里已经设置好这个输出的级别和 AddSource，创建 slog 的 handler 时原样传入。
//
// 返回的错误不需要带包名和输出位置，New 会统一加上。
type Factory func(cfg OutputConfig, opts *slog.HandlerOptions) (h slog.Handler, closer io.Closer, err error)

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Factory)
)

// Register 以 name 注册输出驱动，通常在驱动包的 init() 里调用。
// 名字重复或 f 为 nil 时 panic，同 database/sql.Register。
func Register(name string, f Factory) {
	driversMu.Lock()
	defer driversMu.Unlock()
	if f == nil {
		panic("mlog: Register factory is nil")
	}
	if _, dup := drivers[name]; dup {
		panic("mlog: Register called twice for driver " + name)
	}
	drivers[name] = f
}

// Drivers 返回排好序的已注册驱动名。
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	return slices.Sorted(maps.Keys(drivers))
}

// newHandler 按 format 创建写到 w 的标准库 handler，format 为空时用 def。
func newHandler(w io.Writer, format, def string, opts *slog.HandlerOptions) slog.Handler {
	if format == "" {
		format = def
	}
	if format == formatJSON {
		return slog.NewJSONHandler(w, opts)
	}
	return slog.NewTextHandler(w, opts)
}

// lookupDriver 按名字查找驱动。
func lookupDriver(name string) (Factory, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	f, ok := drivers[name]
	return f, ok
}
