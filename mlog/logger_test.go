package mlog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memOutput 是测试驱动 mem 的输出：日志以 JSON 写进 buf，并记录被关闭的次数。
type memOutput struct {
	buf      bytes.Buffer
	closed   int
	closeErr error
}

func (o *memOutput) Close() error {
	o.closed++
	return o.closeErr
}

// records 把 buf 里的 JSON 日志按行解析出来。
func (o *memOutput) records(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(o.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		require.NoError(t, json.Unmarshal(sc.Bytes(), &m), "line: %s", sc.Text())
		out = append(out, m)
	}
	require.NoError(t, sc.Err())
	return out
}

func init() {
	// mem 驱动：参数 out 是 *memOutput；参数 fail 不为空时返回这个错误；
	// 参数 nil_handler 为 true 时什么都不返回，模拟有缺陷的驱动。
	Register("mem", func(cfg OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		if msg, ok := cfg.Options["fail"].(string); ok {
			return nil, nil, errors.New(msg)
		}
		if cfg.Options["nil_handler"] == true {
			return nil, nil, nil
		}
		out, ok := cfg.Options["out"].(*memOutput)
		if !ok {
			return nil, nil, errors.New("out is required")
		}
		return slog.NewJSONHandler(&out.buf, opts), out, nil
	})
}

// memConfig 返回写到 out 的 mem 输出配置。
func memConfig(out *memOutput, level string) OutputConfig {
	return OutputConfig{Driver: "mem", Level: level, Options: map[string]any{"out": out}}
}

// newMemLogger 创建写到 outs 的 Logger，测试结束时关闭。
func newMemLogger(t *testing.T, level string, outs ...*memOutput) *Logger {
	t.Helper()
	cfg := Config{Level: level}
	for _, o := range outs {
		cfg.Outputs = append(cfg.Outputs, memConfig(o, ""))
	}
	l, err := New(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func TestNewMultipleOutputs(t *testing.T) {
	a, b := &memOutput{}, &memOutput{}
	l := newMemLogger(t, "", a, b)

	l.Slog().Info("hello", "k", 1)

	for _, out := range []*memOutput{a, b} {
		recs := out.records(t)
		require.Len(t, recs, 1)
		assert.Equal(t, "hello", recs[0]["msg"])
		assert.Equal(t, "INFO", recs[0]["level"])
		assert.EqualValues(t, 1, recs[0]["k"])
		assert.NotContains(t, recs[0], "channel")
	}
}

func TestNewOutputLevels(t *testing.T) {
	tests := []struct {
		name           string
		global         string
		levelA, levelB string
		level          slog.Level
		wantA, wantB   bool
	}{
		{name: "debug only in output a", global: "info", levelA: "debug", level: slog.LevelDebug, wantA: true},
		{name: "info in both", global: "info", levelA: "debug", level: slog.LevelInfo, wantA: true, wantB: true},
		{name: "default global level is info", levelB: "debug", level: slog.LevelDebug, wantB: true},
		{name: "warn only in output a", global: "warn", levelB: "error", level: slog.LevelWarn, wantA: true},
		{name: "error in both", global: "WARN", levelB: "error", level: slog.LevelError, wantA: true, wantB: true},
		{name: "below all levels", global: "error", levelA: "error", level: slog.LevelWarn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := &memOutput{}, &memOutput{}
			l, err := New(Config{Level: tt.global, Outputs: []OutputConfig{memConfig(a, tt.levelA), memConfig(b, tt.levelB)}})
			require.NoError(t, err)
			t.Cleanup(func() { _ = l.Close() })

			l.Slog().Log(context.Background(), tt.level, "m")

			assert.Equal(t, tt.wantA, len(a.records(t)) == 1, "output a")
			assert.Equal(t, tt.wantB, len(b.records(t)) == 1, "output b")
			assert.Equal(t, tt.wantA || tt.wantB, l.Handler().Enabled(context.Background(), tt.level))
		})
	}
}

func TestNewError(t *testing.T) {
	ok := &memOutput{}
	tests := []struct {
		name    string
		cfg     Config
		wantErr error
		wantMsg string
	}{
		{name: "invalid config", cfg: Config{}, wantErr: ErrNoOutputs},
		{
			name:    "driver error",
			cfg:     Config{Outputs: []OutputConfig{{Driver: "mem", Options: map[string]any{"fail": "boom"}}}},
			wantMsg: "mlog: outputs[0] (mem): boom",
		},
		{
			name:    "nil handler",
			cfg:     Config{Outputs: []OutputConfig{{Driver: "mem", Options: map[string]any{"nil_handler": true}}}},
			wantMsg: "mlog: outputs[0] (mem): driver returned nil handler",
		},
		{
			name:    "unknown option",
			cfg:     Config{Outputs: []OutputConfig{memConfig(ok, ""), {Driver: "console", Options: map[string]any{"colour": true}}}},
			wantMsg: "mlog: outputs[1] (console): decode options",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, err := New(tt.cfg)
			assert.Nil(t, l)
			require.Error(t, err)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
			}
			assert.ErrorContains(t, err, tt.wantMsg)
		})
	}
}

func TestNewClosesCreatedOutputsOnError(t *testing.T) {
	a, b := &memOutput{}, &memOutput{closeErr: errors.New("close b")}
	failing := OutputConfig{Driver: "mem", Options: map[string]any{"fail": "boom"}}
	untouched := &memOutput{}

	_, err := New(Config{Outputs: []OutputConfig{memConfig(a, ""), memConfig(b, ""), failing, memConfig(untouched, "")}})

	require.Error(t, err)
	assert.ErrorContains(t, err, "boom")
	assert.ErrorContains(t, err, "close b")
	assert.Equal(t, 1, a.closed)
	assert.Equal(t, 1, b.closed)
	assert.Equal(t, 0, untouched.closed)
}

func TestChannel(t *testing.T) {
	out := &memOutput{}
	l := newMemLogger(t, "", out)

	order := l.Channel("order")
	assert.Same(t, order, l.Channel("order"))
	assert.NotSame(t, order, l.Channel("user"))

	order.Info("created")
	l.Channel("user").Info("login")
	l.Slog().Info("root")

	recs := out.records(t)
	require.Len(t, recs, 3)
	assert.Equal(t, "order", recs[0]["channel"])
	assert.Equal(t, "user", recs[1]["channel"])
	assert.NotContains(t, recs[2], "channel")
}

// TestOutputChannels 检查配了 channels 的输出只写这些通道的日志，没配的输出写所有日志。
func TestOutputChannels(t *testing.T) {
	all, audit, two := &memOutput{}, &memOutput{}, &memOutput{}
	auditCfg, twoCfg := memConfig(audit, ""), memConfig(two, "")
	auditCfg.Channels = []string{"audit"}
	twoCfg.Channels = []string{"order", "audit"}
	l, err := New(Config{Outputs: []OutputConfig{memConfig(all, ""), auditCfg, twoCfg}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	l.Channel("order").Info("created")
	l.Channel("audit").Info("login")
	l.Channel("user").With("k", 1).WithGroup("g").Info("profile")
	l.Slog().Info("root")
	l.Slog().Info("field, not a channel", "channel", "audit")
	l.Channel("order").WithGroup("g").With("channel", "audit").Info("in a group")
	l.Slog().With("channel", "audit").Info("with")

	msgs := func(out *memOutput) []string {
		var m []string
		for _, r := range out.records(t) {
			m = append(m, r["msg"].(string))
		}
		return m
	}
	assert.Equal(t, []string{"created", "login", "profile", "root", "field, not a channel", "in a group", "with"}, msgs(all))
	assert.Equal(t, []string{"login", "with"}, msgs(audit))
	assert.Equal(t, []string{"created", "login", "in a group", "with"}, msgs(two))
	assert.False(t, l.Channel("audit").Handler().Enabled(context.Background(), slog.LevelDebug), "levels still apply")
}

func TestChannelConcurrent(t *testing.T) {
	out := &memOutput{}
	l := newMemLogger(t, "", out)

	const n = 16
	got := make([]*slog.Logger, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			got[i] = l.Channel("order")
			got[i].Info("m")
		})
	}
	wg.Wait()

	for _, lg := range got {
		assert.Same(t, got[0], lg)
	}
	assert.Len(t, out.records(t), n)
}

func TestHandler(t *testing.T) {
	out := &memOutput{}
	l := newMemLogger(t, "", out)

	assert.Same(t, l.Slog().Handler(), l.Handler())
	slog.New(l.Handler()).InfoContext(WithAttrs(context.Background(), slog.String("request_id", "r1")), "m")

	recs := out.records(t)
	require.Len(t, recs, 1)
	assert.Equal(t, "r1", recs[0]["request_id"])
}

func TestClose(t *testing.T) {
	closeErr := errors.New("disk full")
	tests := []struct {
		name    string
		outs    []*memOutput
		wantErr error
	}{
		{name: "ok", outs: []*memOutput{{}, {}}},
		{name: "error", outs: []*memOutput{{}, {closeErr: closeErr}}, wantErr: closeErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{}
			for _, o := range tt.outs {
				cfg.Outputs = append(cfg.Outputs, memConfig(o, ""))
			}
			l, err := New(cfg)
			require.NoError(t, err)

			for range 3 {
				err := l.Close()
				if tt.wantErr == nil {
					assert.NoError(t, err)
				} else {
					assert.ErrorIs(t, err, tt.wantErr)
				}
			}
			for _, o := range tt.outs {
				assert.Equal(t, 1, o.closed)
			}
		})
	}
}

func TestCloseWithoutClosers(t *testing.T) {
	l, err := New(Config{Outputs: []OutputConfig{{Driver: "console"}}})
	require.NoError(t, err)
	assert.NoError(t, l.Close())
	assert.NoError(t, l.Close())
}
