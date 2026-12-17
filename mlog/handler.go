package mlog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"sync/atomic"
)

// ErrCallDepth 表示记录日志时嵌套太深：输出处理一条日志时又记录日志，层层嵌套超过 5 层。
// 超过时这条日志不再交给输出，只写到标准输出。
var ErrCallDepth = errors.New("mlog: max call depth exceeded")

// maxCallDepth 是处理一条日志时最多嵌套记录日志的层数。
const maxCallDepth = 5

// depthKey 是 ctx 里保存当前嵌套层数的 key。
type depthKey struct{}

// active 是所有 Logger 正在交给输出处理、还没返回的日志条数。为 0 时没有任何 goroutine
// 处在 Handle 调用输出的过程中，当前调用不可能是嵌套的，不用数调用栈（没有并发日志时零开销）。
var active atomic.Int64

// handleCallPC 是 (*rootHandler).Handle 里调用输出（h.next.Handle）这一处的返回地址。
// 嵌套记录日志时，外层 Handle 在调用栈里留下的正是这个地址，数它出现几次就知道嵌套了几层。
var handleCallPC uintptr

// pcProbe 是 init 里用来取 handleCallPC 的 handler：Handle 记下调用者的返回地址。
// 嵌入 slog.Handler 只为满足接口，其他方法不会被调用。
type pcProbe struct{ slog.Handler }

// Handle 记下调用它的 (*rootHandler).Handle 里的返回地址。
func (pcProbe) Handle(context.Context, slog.Record) error {
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:]) // 跳过 runtime.Callers 和 pcProbe.Handle
	handleCallPC = pcs[0]
	return nil
}

// init 让一条日志走一遍 (*rootHandler).Handle，由 pcProbe 记下 handleCallPC。
func init() {
	var h slog.Handler = &rootHandler{next: pcProbe{}}
	_ = h.Handle(context.Background(), slog.Record{})
}

// rootHandler 是 Logger 的根 handler：
//   - 把 ctx 里的字段（见 WithAttrs）加到每条日志上，和调用时传入的字段一样放进 WithGroup 打开的组里；
//   - 限制嵌套层数，输出处理日志时又记录日志、超过 maxCallDepth 层就丢弃，防止无限递归。
//     层数记在 ctx 里；ctx 没传下来时（如用了 context.Background()）数当前 goroutine 调用栈里的 Handle；
//   - 交给所有输出，有输出写失败时把这条日志和失败原因写到 fallback。
type rootHandler struct {
	next     slog.Handler // 所有输出组成的 MultiHandler
	fallback slog.Handler // 输出写失败时使用，和 next 有同样的 WithAttrs、WithGroup
}

// Enabled 交给 next 判断：任意一个输出启用了这个级别就返回 true。
func (h *rootHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

// Handle 把 ctx 里的字段加到 r 上，检查嵌套层数后交给 next；失败时写到 fallback 并返回错误。
//
// 不能内联：handleDepth 靠它在调用栈里留下的返回地址识别嵌套。
//
//go:noinline
func (h *rootHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if attrs := attrsFrom(ctx); len(attrs) > 0 {
		r = r.Clone() // 不修改调用方可能共享的 Record
		r.AddAttrs(attrs...)
	}
	depth, ok := ctx.Value(depthKey{}).(int)
	if !ok && active.Load() > 0 {
		// ctx 里没有层数：可能是最外层，也可能是输出记录日志时没把 ctx 传下来，数调用栈
		depth = handleDepth()
	}
	if depth >= maxCallDepth {
		h.report(ctx, r, ErrCallDepth)
		return ErrCallDepth
	}
	active.Add(1)
	defer active.Add(-1)
	err := h.next.Handle(context.WithValue(ctx, depthKey{}, depth+1), r)
	if err != nil {
		h.report(ctx, r, err)
	}
	return err
}

// WithAttrs 返回同时给 next 和 fallback 带上 attrs 的 handler。
func (h *rootHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &rootHandler{next: h.next.WithAttrs(attrs), fallback: h.fallback.WithAttrs(attrs)}
}

// WithGroup 返回同时给 next 和 fallback 打开组 name 的 handler。
func (h *rootHandler) WithGroup(name string) slog.Handler {
	return &rootHandler{next: h.next.WithGroup(name), fallback: h.fallback.WithGroup(name)}
}

// handleDepth 返回当前 goroutine 的调用栈里有几层 (*rootHandler).Handle 正在调用输出。
func handleDepth() int {
	var pcs [64]uintptr
	depth := 0
	for skip := 3; ; { // 跳过 runtime.Callers、handleDepth 和调用它的 Handle
		n := runtime.Callers(skip, pcs[:])
		for _, pc := range pcs[:n] {
			if pc == handleCallPC {
				depth++
			}
		}
		if n < len(pcs) {
			return depth
		}
		skip += n
	}
}

// report 把 r 连同失败原因 err（字段 log_error）写到 fallback；写 fallback 也失败时放弃。
func (h *rootHandler) report(ctx context.Context, r slog.Record, err error) {
	r = r.Clone()
	r.AddAttrs(slog.String("log_error", err.Error()))
	_ = h.fallback.Handle(ctx, r)
}

// channelHandler 包装配了 channels 的输出，只把这些通道的日志交给它。通道是 Logger.Channel 用 WithAttrs 加的
// channel 属性，在 WithAttrs 时记下；记录日志时传入的 channel 字段、组里的 channel 属性都不算。
type channelHandler struct {
	slog.Handler
	channels []string // 要写的通道
	channel  string   // 当前的通道，没有时为空
	grouped  bool     // 打开过组：之后 WithAttrs 的属性在组里
}

// Enabled 在当前通道是要写的通道时交给被包装的 handler 判断，否则返回 false：MultiHandler 不会把日志交给它。
func (h *channelHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.channel != "" && slices.Contains(h.channels, h.channel) && h.Handler.Enabled(ctx, l)
}

// WithAttrs 返回带上 attrs 的 handler，attrs 里有不在组里的 channel 属性时更新当前通道。
func (h *channelHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.Handler = h.Handler.WithAttrs(attrs)
	if !h.grouped {
		for _, a := range attrs {
			if a.Key == channelKey {
				c.channel = a.Value.String()
			}
		}
	}
	return &c
}

// WithGroup 返回打开组 name 的 handler。
func (h *channelHandler) WithGroup(name string) slog.Handler {
	c := *h
	c.Handler = h.Handler.WithGroup(name)
	c.grouped = c.grouped || name != "" // slog 约定空的组名不打开组
	return &c
}

// outputHandler 包装一个输出的 handler，写失败时在错误前加上输出的位置，如 outputs[1] (file)。
type outputHandler struct {
	slog.Handler
	name string
}

// Handle 交给被包装的 handler，出错时加上输出的位置。
func (h *outputHandler) Handle(ctx context.Context, r slog.Record) error {
	if err := h.Handler.Handle(ctx, r); err != nil {
		return fmt.Errorf("%s: %w", h.name, err)
	}
	return nil
}

// WithAttrs 返回同样会加上输出位置的 handler。
func (h *outputHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &outputHandler{Handler: h.Handler.WithAttrs(attrs), name: h.name}
}

// WithGroup 返回同样会加上输出位置的 handler。
func (h *outputHandler) WithGroup(name string) slog.Handler {
	return &outputHandler{Handler: h.Handler.WithGroup(name), name: h.name}
}
