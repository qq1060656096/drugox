package mlog

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// handleFunc 是测试驱动 func 的处理函数。
type handleFunc = func(ctx context.Context, r slog.Record) error

// funcHandler 是测试驱动 func 的 handler：Handle 调用 fn，忽略 WithAttrs、WithGroup。
type funcHandler struct {
	level slog.Leveler
	fn    handleFunc
}

func (h *funcHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level.Level() }
func (h *funcHandler) Handle(ctx context.Context, r slog.Record) error {
	return h.fn(ctx, r)
}
func (h *funcHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *funcHandler) WithGroup(string) slog.Handler      { return h }

func init() {
	// func 驱动：参数 handle 是 handleFunc，每条日志都交给它处理。
	Register("func", func(cfg OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		fn, ok := cfg.Options["handle"].(handleFunc)
		if !ok {
			return nil, nil, errors.New("handle is required")
		}
		return &funcHandler{level: opts.Level, fn: fn}, nil, nil
	})
}

// funcConfig 返回优先级为 priority、用 fn 处理日志的 func 输出配置。
func funcConfig(priority int, fn handleFunc) OutputConfig {
	return OutputConfig{Driver: "func", Priority: priority, Options: map[string]any{"handle": fn}}
}

// newTestLogger 创建输出写失败时写到 fallback 的 Logger，测试结束时关闭。
func newTestLogger(t *testing.T, fallback io.Writer, outputs ...OutputConfig) *Logger {
	t.Helper()
	l, err := newLogger(Config{Outputs: outputs}, fallback)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestOutputPriority(t *testing.T) {
	tests := []struct {
		name       string
		priorities []int // 输出 a、b、c 的优先级
		want       []string
	}{
		{name: "default keeps config order", priorities: []int{0, 0, 0}, want: []string{"a", "b", "c"}},
		{name: "higher first", priorities: []int{0, 10, 5}, want: []string{"b", "c", "a"}},
		{name: "ties keep config order", priorities: []int{-1, 3, 3}, want: []string{"b", "c", "a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			var outputs []OutputConfig
			for i, name := range []string{"a", "b", "c"} {
				outputs = append(outputs, funcConfig(tt.priorities[i], func(context.Context, slog.Record) error {
					got = append(got, name)
					return nil
				}))
			}
			l := newTestLogger(t, io.Discard, outputs...)

			l.Slog().Info("m")

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestOutputErrorWritesFallback(t *testing.T) {
	var fallback bytes.Buffer
	ok := &memOutput{}
	l := newTestLogger(t, &fallback,
		funcConfig(0, func(context.Context, slog.Record) error { return errors.New("disk full") }),
		memConfig(ok, ""),
	)
	ctx := WithAttrs(context.Background(), slog.String("request_id", "r1"))

	l.Channel("order").InfoContext(ctx, "paid", "id", 42)

	// 其他输出照常收到
	require.Len(t, ok.records(t), 1)
	// 这条日志连同失败原因写到 fallback
	line := fallback.String()
	for _, want := range []string{
		"level=INFO", "msg=paid", "channel=order", "id=42", "request_id=r1",
		`log_error="outputs[0] (func): disk full"`,
	} {
		assert.Contains(t, line, want)
	}

	// 直接调用 Handle 能拿到错误
	r := slog.NewRecord(time.Now(), slog.LevelInfo, "m", 0)
	err := l.Handler().Handle(ctx, r)
	assert.EqualError(t, err, "outputs[0] (func): disk full")
}

func TestOutputSuccessSkipsFallback(t *testing.T) {
	var fallback bytes.Buffer
	l := newTestLogger(t, &fallback, memConfig(&memOutput{}, ""))

	l.Slog().Info("m")

	assert.Empty(t, fallback.String())
}

func TestCallDepth(t *testing.T) {
	var fallback bytes.Buffer
	var l *Logger
	calls := 0
	// 输出处理日志时又用收到的 ctx 记录日志，会无限递归
	l = newTestLogger(t, &fallback, funcConfig(0, func(ctx context.Context, _ slog.Record) error {
		calls++
		l.Channel("inner").InfoContext(ctx, "nested")
		return nil
	}))

	for range 2 { // 层数记在 ctx 里，上一条日志不影响下一条
		calls = 0
		fallback.Reset()

		l.Slog().Info("outer")

		assert.Equal(t, maxCallDepth, calls)
		lines := strings.Split(strings.TrimSpace(fallback.String()), "\n")
		require.Len(t, lines, 1)
		assert.Contains(t, lines[0], "msg=nested")
		assert.Contains(t, lines[0], `log_error="mlog: max call depth exceeded"`)
	}
}

func TestCallDepthWithoutContext(t *testing.T) {
	tests := []struct {
		name string
		log  func(l *Logger, ctx context.Context) // 输出处理日志时怎样再记录日志
	}{
		{name: "background ctx", log: func(l *Logger, _ context.Context) {
			l.Channel("inner").InfoContext(context.Background(), "nested")
		}},
		{name: "no ctx", log: func(l *Logger, _ context.Context) {
			l.Channel("inner").Info("nested") //nolint:sloglint // 故意不传 ctx，测试数调用栈
		}},
		{name: "mixed", log: func(l *Logger, ctx context.Context) {
			if d, _ := ctx.Value(depthKey{}).(int); d%2 == 0 {
				l.Channel("inner").InfoContext(ctx, "nested")
				return
			}
			l.Channel("inner").Info("nested") //nolint:sloglint // 故意不传 ctx，测试数调用栈
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fallback bytes.Buffer
			var l *Logger
			calls := 0
			l = newTestLogger(t, &fallback, funcConfig(0, func(ctx context.Context, _ slog.Record) error {
				calls++
				tt.log(l, ctx)
				return nil
			}))

			l.Slog().Info("outer")

			assert.Equal(t, maxCallDepth, calls)
			assert.Contains(t, fallback.String(), `log_error="mlog: max call depth exceeded"`)
			assert.Zero(t, active.Load(), "active is back to 0")
		})
	}
}

// deep 先递归 n 层再调用 fn，用来把调用栈加深。
func deep(n int, fn func()) {
	if n == 0 {
		fn()
		return
	}
	deep(n-1, fn)
}

// TestCallDepthDeepStack 验证嵌套的 Handle 之间隔着很多层调用、超过 handleDepth 一次取的 64 帧时，
// 不带 ctx 的嵌套日志仍然能数清层数。
func TestCallDepthDeepStack(t *testing.T) {
	var fallback bytes.Buffer
	var l *Logger
	calls := 0
	l = newTestLogger(t, &fallback, funcConfig(0, func(context.Context, slog.Record) error {
		calls++
		deep(100, func() {
			l.Channel("inner").Info("nested") //nolint:sloglint // 故意不传 ctx，测试数调用栈
		})
		return nil
	}))

	l.Slog().Info("outer")

	assert.Equal(t, maxCallDepth, calls)
	assert.Contains(t, fallback.String(), `log_error="mlog: max call depth exceeded"`)
	assert.Zero(t, active.Load(), "active is back to 0")
}

func TestCallDepthConcurrent(t *testing.T) {
	// 多个 goroutine 同时记录日志时 active > 0，会去数调用栈，但不能把并发误判成嵌套
	var fallback bytes.Buffer
	out := &memOutput{}
	var mu sync.Mutex
	l := newTestLogger(t, &fallback,
		funcConfig(0, func(context.Context, slog.Record) error {
			time.Sleep(time.Millisecond) // 让各 goroutine 的处理过程重叠
			return nil
		}),
		OutputConfig{Driver: "func", Options: map[string]any{"handle": handleFunc(func(ctx context.Context, r slog.Record) error {
			mu.Lock()
			defer mu.Unlock()
			return slog.NewJSONHandler(&out.buf, nil).Handle(ctx, r)
		})}},
	)

	const n = 32
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { l.Slog().Info("m") })
	}
	wg.Wait()

	assert.Len(t, out.records(t), n)
	assert.Empty(t, fallback.String())
}

func TestHandleCallPC(t *testing.T) {
	require.NotZero(t, handleCallPC)
	f := runtime.FuncForPC(handleCallPC - 1)
	require.NotNil(t, f)
	assert.True(t, strings.HasSuffix(f.Name(), ".(*rootHandler).Handle"), f.Name())
}

func TestCallDepthError(t *testing.T) {
	l := newTestLogger(t, io.Discard, memConfig(&memOutput{}, ""))
	ctx := context.WithValue(context.Background(), depthKey{}, maxCallDepth)

	err := l.Handler().Handle(ctx, slog.NewRecord(time.Now(), slog.LevelInfo, "m", 0))

	assert.ErrorIs(t, err, ErrCallDepth)
}

func TestHandleNilContext(t *testing.T) {
	out := &memOutput{}
	l := newTestLogger(t, io.Discard, memConfig(out, ""))

	//nolint:staticcheck // 测试 handler 能处理 nil ctx
	err := l.Handler().Handle(nil, slog.NewRecord(time.Now(), slog.LevelInfo, "m", 0))

	require.NoError(t, err)
	assert.Len(t, out.records(t), 1)
}
