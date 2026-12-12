package mlog

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseLevel(t *testing.T) {
	tests := []struct {
		in      string
		want    slog.Level
		wantErr bool
	}{
		{in: "", want: slog.LevelWarn}, // 默认值
		{in: "debug", want: slog.LevelDebug},
		{in: "INFO", want: slog.LevelInfo},
		{in: "warn", want: slog.LevelWarn},
		{in: "Warning", want: slog.LevelWarn},
		{in: "error", want: slog.LevelError},
		{in: "info+2", want: slog.LevelInfo + 2},
		{in: "error-1", want: slog.LevelError - 1},
		{in: "warning+1", want: slog.LevelWarn + 1},
		{in: "notice", wantErr: true},
		{in: "critical", wantErr: true},
		{in: "trace", wantErr: true},
		{in: "info+x", wantErr: true},
		{in: "+2", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseLevel(tt.in, slog.LevelWarn)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSeverity(t *testing.T) {
	tests := []struct {
		level slog.Level
		want  int
	}{
		{slog.LevelError + 4, 3},
		{slog.LevelError, 3},
		{slog.LevelWarn + 1, 4},
		{slog.LevelWarn, 4},
		{slog.LevelInfo + 2, 6},
		{slog.LevelInfo, 6},
		{slog.LevelDebug, 7},
		{slog.LevelDebug - 4, 7},
	}
	for _, tt := range tests {
		t.Run(tt.level.String(), func(t *testing.T) {
			assert.Equal(t, tt.want, Severity(tt.level))
		})
	}
}

// 日志里的级别名同 slog：WARN、ERROR、ERROR+4。
func TestOutputLevelNames(t *testing.T) {
	out := &memOutput{}
	l, err := New(Config{Level: "warn", Outputs: []OutputConfig{memConfig(out, "")}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	ctx := context.Background()

	l.Slog().Log(ctx, slog.LevelInfo+2, "below warn")
	l.Slog().Log(ctx, slog.LevelWarn, "w")
	l.Slog().Log(ctx, slog.LevelError, "e")
	l.Slog().Log(ctx, slog.LevelError+4, "e4")

	var got []string
	for _, rec := range out.records(t) {
		got = append(got, rec["level"].(string))
	}
	assert.Equal(t, []string{"WARN", "ERROR", "ERROR+4"}, got)
}

func TestOutputAddSource(t *testing.T) {
	with, without := &memOutput{}, &memOutput{}
	withCfg := memConfig(with, "")
	withCfg.AddSource = true
	l, err := New(Config{Outputs: []OutputConfig{withCfg, memConfig(without, "")}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	l.Channel("order").Info("m")

	recs := with.records(t)
	require.Len(t, recs, 1)
	source, ok := recs[0]["source"].(map[string]any)
	require.True(t, ok, "source: %v", recs[0]["source"])
	assert.True(t, strings.HasSuffix(source["file"].(string), "level_test.go"), source["file"])
	assert.Contains(t, source["function"], "TestOutputAddSource")
	assert.NotContains(t, without.records(t)[0], "source")
}
