package mlog

import (
	"context"
	"log/slog"
	"slices"
)

// ctxKey 是 ctx 里保存日志字段的 key。
type ctxKey struct{}

// WithAttrs 返回带上 attrs 的新 ctx，之后用这个 ctx 记录的日志都会自动带上这些字段。
// 多次调用是追加，不覆盖已有字段；同名字段会重复出现。
func WithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	if len(attrs) == 0 {
		return ctx
	}
	return context.WithValue(ctx, ctxKey{}, slices.Concat(attrsFrom(ctx), attrs))
}

// AttrsFromContext 返回 ctx 里通过 WithAttrs 保存的字段（副本），没有时返回 nil。
func AttrsFromContext(ctx context.Context) []slog.Attr {
	return slices.Clone(attrsFrom(ctx))
}

// attrsFrom 返回 ctx 里保存的字段，不复制，调用方不能修改。
func attrsFrom(ctx context.Context) []slog.Attr {
	if ctx == nil {
		return nil
	}
	attrs, _ := ctx.Value(ctxKey{}).([]slog.Attr)
	return attrs
}
