package mlog

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync"
)

// Logger 管理日志的所有输出，并按通道提供 *slog.Logger，可以并发使用。
type Logger struct {
	root     *slog.Logger
	closers  []io.Closer
	channels sync.Map // 通道名 → *slog.Logger

	closeOnce sync.Once
	closeErr  error
}

// New 校验配置，按顺序创建每个输出，返回 Logger。
// 某个输出创建失败时，会关闭已创建的输出再返回错误。
//
// 记录日志时，输出按 Priority 从大到小执行，相同时按配置顺序；
// 有输出写失败时，这条日志会连同失败原因（log_error 字段）以 text 格式写到标准输出。
func New(cfg Config) (*Logger, error) {
	return newLogger(cfg, os.Stdout)
}

// newLogger 同 New，输出写失败时把日志写到 fallback。
func newLogger(cfg Config, fallback io.Writer) (*Logger, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	// Validate 已经保证级别能解析、驱动已注册
	level, _ := parseLevel(cfg.Level, slog.LevelInfo)
	type output struct {
		h        slog.Handler
		priority int
	}
	outputs := make([]output, 0, len(cfg.Outputs))
	var closers []io.Closer
	for i, o := range cfg.Outputs {
		name := fmt.Sprintf("outputs[%d] (%s)", i, o.Driver)
		f, _ := lookupDriver(o.Driver)
		lvl, _ := parseLevel(o.Level, level)
		h, c, err := f(o, &slog.HandlerOptions{Level: lvl, AddSource: o.AddSource})
		if err == nil && h == nil {
			err = errors.New("driver returned nil handler")
		}
		if err != nil {
			err = fmt.Errorf("mlog: %s: %w", name, err)
			return nil, errors.Join(err, closeAll(closers))
		}
		if c != nil {
			closers = append(closers, c)
		}
		h = &outputHandler{Handler: h, name: name}
		if len(o.Channels) > 0 {
			h = &channelHandler{Handler: h, channels: slices.Clone(o.Channels)}
		}
		outputs = append(outputs, output{h: h, priority: o.Priority})
	}
	// priority 大的先执行；稳定排序，相同时保持配置顺序
	slices.SortStableFunc(outputs, func(a, b output) int { return cmp.Compare(b.priority, a.priority) })
	handlers := make([]slog.Handler, len(outputs))
	for i, o := range outputs {
		handlers[i] = o.h
	}
	h := &rootHandler{
		next:     slog.NewMultiHandler(handlers...),
		fallback: slog.NewTextHandler(fallback, nil),
	}
	return &Logger{root: slog.New(h), closers: closers}, nil
}

// channelKey 是 Channel 加的属性名。
const channelKey = "channel"

// Channel 返回带 channel=name 属性的 logger，同名通道复用同一个实例。
func (l *Logger) Channel(name string) *slog.Logger {
	if v, ok := l.channels.Load(name); ok {
		return v.(*slog.Logger)
	}
	v, _ := l.channels.LoadOrStore(name, l.root.With(slog.String(channelKey, name)))
	return v.(*slog.Logger)
}

// Slog 返回不带 channel 属性的根 logger。
func (l *Logger) Slog() *slog.Logger {
	return l.root
}

// Handler 返回根 handler：先把 ctx 里的字段加到日志上，再按 Priority 分发给所有输出；
// 限制嵌套记录的层数，有输出写失败时写到标准输出。
func (l *Logger) Handler() slog.Handler {
	return l.root.Handler()
}

// Close 关闭所有需要关闭的输出（如文件），多次调用安全，之后的调用返回第一次的结果。
// 关闭后不应再记录日志。
func (l *Logger) Close() error {
	l.closeOnce.Do(func() {
		l.closeErr = closeAll(l.closers)
	})
	return l.closeErr
}

// closeAll 按创建的相反顺序关闭 closers，汇总所有错误。
func closeAll(closers []io.Closer) error {
	var errs []error
	for _, c := range slices.Backward(closers) {
		if err := c.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("mlog: close: %w", err)
	}
	return nil
}
