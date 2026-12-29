package mdb

import (
	"log/slog"

	"gorm.io/gorm"
)

type options struct {
	log   *slog.Logger
	hooks []func(*gorm.Config)
}

// Option 配置管理器打开连接池的方式。
type Option func(*options)

func newOptions(opts ...Option) options {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if o.log == nil {
		o.log = slog.Default()
	}
	return o
}

// WithLogger 指定 SQL 日志的接收者。最后一次设置生效，传入 nil 时使用 slog.Default()。
// 失败的 SQL 按 ERROR 记，慢查询按 WARN 记，其余的按 DEBUG 记。
func WithLogger(l *slog.Logger) Option {
	return func(o *options) { o.log = l }
}

// WithGormConfig 在每次开池前按传入顺序修改独立的 GORM 配置，忽略 nil 回调。
// 回调内不要对同一管理器调用 AddConn、AcquireConn、ResolveConn 或 Close。
func WithGormConfig(fn func(*gorm.Config)) Option {
	return func(o *options) {
		if fn != nil {
			o.hooks = append(o.hooks, fn)
		}
	}
}
