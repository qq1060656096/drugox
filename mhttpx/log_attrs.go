package mhttpx

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"

	"github.com/qq1060656096/drugox/mlog"
)

// logAttrsKey 是 ctx 里保存 logAttrs 的 key。
type logAttrsKey struct{}

// logAttrs 收集处理一次请求时用 WithLogAttrs 加的字段，给外层的 AccessLog、Recoverer 用：
// 里层换的 ctx 传不回外层，所以外层先在 ctx 里放好它。处理器可能在别的 goroutine 里加字段，读写都要加锁。
type logAttrs struct {
	mu    sync.Mutex
	attrs []slog.Attr
}

// add 追加 attrs。
func (l *logAttrs) add(attrs []slog.Attr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attrs = append(l.attrs, attrs...)
}

// from 返回第 n 个以后的字段（副本）。
func (l *logAttrs) from(n int) []slog.Attr {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.attrs[n:])
}

// WithLogAttrs 给这次请求的日志加上 attrs：返回带上它们的新 ctx，之后用这个 ctx 记录的日志自动带上（和 mlog.WithAttrs 一样），
// 外层的 AccessLog、Recoverer 记这次请求的日志时也带上。在处理请求的过程中才知道的字段用它加，如鉴权后得到的租户、用户。
//
// 多次调用是追加，同名字段会重复出现。外面没有 AccessLog、Recoverer 时和 mlog.WithAttrs 相同。
func WithLogAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	if l, ok := ctx.Value(logAttrsKey{}).(*logAttrs); ok {
		l.add(attrs)
	}
	return mlog.WithAttrs(ctx, attrs...)
}

// collectLogAttrs 让里层用 WithLogAttrs 加的字段能传出来：返回交给里层的请求，和取这些字段的函数。
// 外层已经放过 logAttrs 时共用一个，函数只返回这之后加的：之前加的已经在 r 的 ctx 里，再返回会重复。
func collectLogAttrs(r *http.Request) (*http.Request, func() []slog.Attr) {
	l, ok := r.Context().Value(logAttrsKey{}).(*logAttrs)
	if !ok {
		l = &logAttrs{}
		r = r.WithContext(context.WithValue(r.Context(), logAttrsKey{}, l))
	}
	n := len(l.from(0))
	return r, func() []slog.Attr { return l.from(n) }
}
