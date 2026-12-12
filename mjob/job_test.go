package mjob

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlog"
)

// entry 是 recordHandler 记下的一条日志。
type entry struct {
	level slog.Level
	msg   string
	attrs map[string]slog.Value // 日志自己的字段
	ctx   []slog.Attr           // ctx 里用 mlog.WithAttrs 放的字段
}

// recordHandler 把日志记在内存里，测试用来检查记了哪些日志、带了哪些字段。
type recordHandler struct {
	mu      sync.Mutex
	entries []entry
}

// Enabled 对所有级别都返回 true。
func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle 记下一条日志。
func (h *recordHandler) Handle(ctx context.Context, r slog.Record) error {
	e := entry{level: r.Level, msg: r.Message, attrs: make(map[string]slog.Value), ctx: mlog.AttrsFromContext(ctx)}
	r.Attrs(func(a slog.Attr) bool {
		e.attrs[a.Key] = a.Value
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, e)
	return nil
}

// WithAttrs 测试里用不到，原样返回。
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup 测试里用不到，原样返回。
func (h *recordHandler) WithGroup(string) slog.Handler { return h }

// messages 返回记下的日志的级别和消息，如 "INFO job started"。
func (h *recordHandler) messages() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var msgs []string
	for _, e := range h.entries {
		msgs = append(msgs, e.level.String()+" "+e.msg)
	}
	return msgs
}

// last 返回最后一条日志。
func (h *recordHandler) last() entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.entries[len(h.entries)-1]
}

// group 返回 v 这个组里的字段，key → 字符串值。
func group(v slog.Value) map[string]string {
	m := make(map[string]string)
	for _, a := range v.Group() {
		m[a.Key] = a.Value.String()
	}
	return m
}

func TestValidate(t *testing.T) {
	run := func(context.Context) error { return nil }
	tests := []struct {
		name string
		job  Job
		want string // 为空时合法
	}{
		{name: "valid", job: Job{Name: "clean_drafts2", Run: run}},
		{name: "empty name", job: Job{Run: run}, want: `mjob: invalid job: name "", must match [a-z][a-z0-9_]*`},
		{name: "uppercase", job: Job{Name: "Clean", Run: run}, want: `mjob: invalid job: name "Clean", must match [a-z][a-z0-9_]*`},
		{name: "leading digit", job: Job{Name: "1clean", Run: run}, want: `mjob: invalid job: name "1clean", must match [a-z][a-z0-9_]*`},
		{name: "hyphen", job: Job{Name: "clean-files", Run: run}, want: `mjob: invalid job: name "clean-files", must match [a-z][a-z0-9_]*`},
		{name: "colon", job: Job{Name: "article:clean", Run: run}, want: `mjob: invalid job: name "article:clean", must match [a-z][a-z0-9_]*`},
		{name: "no run", job: Job{Name: "clean"}, want: "mjob: invalid job: job clean has no Run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.job.Validate()
			if tt.want == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, ErrInvalidJob)
			assert.EqualError(t, err, tt.want)
		})
	}
}

func TestRun(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		h := &recordHandler{}
		var inside []slog.Attr
		err := Run(t.Context(), slog.New(h), Job{Name: "clean", Run: func(ctx context.Context) error {
			inside = mlog.AttrsFromContext(ctx)
			return nil
		}})
		require.NoError(t, err)
		assert.Equal(t, []slog.Attr{slog.String("job", "clean")}, inside, "the job gets the job field in ctx")
		assert.Equal(t, []string{"INFO job started", "INFO job finished"}, h.messages())
		last := h.last()
		assert.Equal(t, []slog.Attr{slog.String("job", "clean")}, last.ctx)
		assert.Equal(t, slog.KindDuration, last.attrs["duration"].Kind())
	})

	t.Run("error", func(t *testing.T) {
		h := &recordHandler{}
		boom := errors.New("boom")
		err := Run(t.Context(), slog.New(h), Job{Name: "clean", Run: func(context.Context) error { return boom }})
		assert.ErrorIs(t, err, boom)
		assert.EqualError(t, err, "mjob: job clean: boom")
		assert.Equal(t, []string{"INFO job started", "ERROR job failed"}, h.messages())
		last := h.last()
		assert.Equal(t, "mjob: job clean: boom", group(last.attrs["error"])["msg"])
		assert.Equal(t, slog.KindDuration, last.attrs["duration"].Kind())
		assert.Equal(t, []slog.Attr{slog.String("job", "clean")}, last.ctx)
	})

	t.Run("panic", func(t *testing.T) {
		h := &recordHandler{}
		err := Run(t.Context(), slog.New(h), Job{Name: "clean", Run: func(context.Context) error { panic("boom") }})
		assert.EqualError(t, err, "mjob: job clean panicked: boom")
		assert.Equal(t, []string{"INFO job started", "ERROR job failed"}, h.messages())
		p := group(h.last().attrs["panic"])
		assert.Equal(t, "boom", p["value"])
		assert.True(t, strings.Contains(p["stack"], "mjob.TestRun"), "the stack has the panic site:\n%s", p["stack"])
	})

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := Run(ctx, slog.New(&recordHandler{}), Job{Name: "clean", Run: func(ctx context.Context) error { return ctx.Err() }})
		assert.ErrorIs(t, err, context.Canceled)
	})

	t.Run("default logger", func(t *testing.T) {
		h := &recordHandler{}
		old := slog.Default()
		slog.SetDefault(slog.New(h))
		t.Cleanup(func() { slog.SetDefault(old) })

		require.NoError(t, Run(t.Context(), nil, Job{Name: "clean", Run: func(context.Context) error { return nil }}))
		assert.Equal(t, []string{"INFO job started", "INFO job finished"}, h.messages())
	})
}
