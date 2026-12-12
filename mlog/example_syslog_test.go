//go:build !windows && !plan9

package mlog_test

import (
	"context"
	"io"
	"log/slog"
	"log/syslog"
	"sync"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"

	"github.com/qq1060656096/drugox/mlog"
)

// syslogConn 是 *syslog.Writer 按严重程度写入的方法，测试里换成假的。
type syslogConn interface {
	Emerg(m string) error
	Alert(m string) error
	Crit(m string) error
	Err(m string) error
	Warning(m string) error
	Notice(m string) error
	Info(m string) error
	Debug(m string) error
}

// syslogWriter 把 slog 格式化好的一条日志，按这条日志的级别写进 syslog。
type syslogWriter struct {
	mu    sync.Mutex // syslogHandler.Handle 期间持有，保护 level
	conn  syslogConn
	level slog.Level
}

// Write 按 level 对应的 RFC 5424 严重程度（mlog.Severity：3 err、4 warning、6 info、7 debug）选择写入方法。
func (w *syslogWriter) Write(p []byte) (int, error) {
	c := w.conn
	write := [...]func(string) error{c.Emerg, c.Alert, c.Crit, c.Err, c.Warning, c.Notice, c.Info, c.Debug}
	return len(p), write[mlog.Severity(w.level)](string(p))
}

// syslogHandler 在 slog 的 handler 外面记下每条日志的级别，交给 syslogWriter 使用。
type syslogHandler struct {
	slog.Handler // 写到 w 的 text 或 JSON handler
	w            *syslogWriter
}

func (h *syslogHandler) Handle(ctx context.Context, r slog.Record) error {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	h.w.level = r.Level
	return h.Handler.Handle(ctx, r)
}

func (h *syslogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &syslogHandler{Handler: h.Handler.WithAttrs(attrs), w: h.w}
}

func (h *syslogHandler) WithGroup(name string) slog.Handler {
	return &syslogHandler{Handler: h.Handler.WithGroup(name), w: h.w}
}

// newSyslogHandler 创建写到 conn 的 handler：format 为 json 时用 JSON 格式，否则用 text。
func newSyslogHandler(conn syslogConn, format string, opts *slog.HandlerOptions) slog.Handler {
	w := &syslogWriter{conn: conn}
	var h slog.Handler = slog.NewTextHandler(w, opts)
	if format == "json" {
		h = slog.NewJSONHandler(w, opts)
	}
	return &syslogHandler{Handler: h, w: w}
}

// 编写第三方驱动：syslog，每条日志按自己的级别写进 syslog（同 Drupal 的 syslog 模块）。
// 不能把 *syslog.Writer 直接当 io.Writer 交给 slog，那样所有日志都是 syslog.New 时指定的级别。
// 驱动包在 init() 里注册，应用空导入后，配置里写 driver: syslog、tag: myapp。
func Example_syslogDriver() {
	mlog.Register("syslog", func(cfg mlog.OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		var o struct {
			Tag string `mapstructure:"tag"`
		}
		if err := mapstructure.Decode(cfg.Options, &o); err != nil {
			return nil, nil, err
		}
		// LOG_INFO 只是默认级别，syslogWriter 用 Emerg、Err 等方法按每条日志的级别写入
		conn, err := syslog.New(syslog.LOG_INFO|syslog.LOG_USER, o.Tag)
		if err != nil {
			return nil, nil, err
		}
		return newSyslogHandler(conn, cfg.Format, opts), conn, nil
	})
}

// fakeSyslog 按顺序记下每次写入用的方法。
type fakeSyslog struct{ got []string }

func (f *fakeSyslog) add(name string) error { f.got = append(f.got, name); return nil }
func (f *fakeSyslog) Emerg(string) error    { return f.add("emerg") }
func (f *fakeSyslog) Alert(string) error    { return f.add("alert") }
func (f *fakeSyslog) Crit(string) error     { return f.add("crit") }
func (f *fakeSyslog) Err(string) error      { return f.add("err") }
func (f *fakeSyslog) Warning(string) error  { return f.add("warning") }
func (f *fakeSyslog) Notice(string) error   { return f.add("notice") }
func (f *fakeSyslog) Info(string) error     { return f.add("info") }
func (f *fakeSyslog) Debug(string) error    { return f.add("debug") }

func TestSyslogExampleSeverity(t *testing.T) {
	conn := &fakeSyslog{}
	logger := slog.New(newSyslogHandler(conn, "json", &slog.HandlerOptions{Level: slog.LevelDebug})).With("channel", "order")

	for _, l := range []slog.Level{
		slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError, slog.LevelError + 4,
	} {
		logger.Log(context.Background(), l, "m")
	}

	assert.Equal(t, []string{"debug", "info", "warning", "err", "err"}, conn.got)
}
