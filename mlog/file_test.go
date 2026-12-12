package mlog

import (
	"bufio"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	// blocker 是普通文件，放在它下面的日志目录建不出来
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, nil, 0o644))

	tests := []struct {
		name    string
		options map[string]any
		want    fileOptions
		wantMsg string
	}{
		{
			name:    "defaults",
			options: map[string]any{"path": path},
			want:    fileOptions{Path: path, MaxSize: 100, MaxBackups: 10, MaxAge: 30, Compress: true},
		},
		{
			name: "override",
			options: map[string]any{
				"path": path, "max_size": 5, "max_backups": 0, "max_age": 7, "compress": false,
			},
			want: fileOptions{Path: path, MaxSize: 5, MaxBackups: 0, MaxAge: 7, Compress: false},
		},
		{
			name:    "string values from env",
			options: map[string]any{"path": path, "max_size": "50", "compress": "false"},
			want:    fileOptions{Path: path, MaxSize: 50, MaxBackups: 10, MaxAge: 30, Compress: false},
		},
		{name: "missing path", wantMsg: "path is required"},
		{name: "unknown option", options: map[string]any{"path": path, "max_szie": 1}, wantMsg: "max_szie"},
		{name: "invalid value", options: map[string]any{"path": path, "max_size": "big"}, wantMsg: "decode options"},
		{name: "log directory cannot be created", options: map[string]any{"path": filepath.Join(blocker, "logs", "app.log")}, wantMsg: "not a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := fileWriter(tt.options)
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
				return
			}
			require.NoError(t, err)
			got := fileOptions{Path: w.Filename, MaxSize: w.MaxSize, MaxBackups: w.MaxBackups, MaxAge: w.MaxAge, Compress: w.Compress}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFileFactoryFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	tests := []struct {
		name   string
		format string
		want   slog.Handler
	}{
		{name: "default json", want: &slog.JSONHandler{}},
		{name: "json", format: "json", want: &slog.JSONHandler{}},
		{name: "text", format: "text", want: &slog.TextHandler{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := OutputConfig{Driver: "file", Format: tt.format, Options: map[string]any{"path": path}}
			h, closer, err := fileFactory(cfg, &slog.HandlerOptions{})
			require.NoError(t, err)
			assert.IsType(t, tt.want, h)
			require.NotNil(t, closer)
			assert.NoError(t, closer.Close())
		})
	}
}

func TestFileFactoryError(t *testing.T) {
	h, closer, err := fileFactory(OutputConfig{Driver: "file"}, &slog.HandlerOptions{})
	require.EqualError(t, err, "path is required")
	assert.Nil(t, h)
	assert.Nil(t, closer)
}

func TestFileOutput(t *testing.T) {
	// 目录不存在，要自动创建
	path := filepath.Join(t.TempDir(), "runtime", "logs", "app.log")
	l, err := New(Config{
		Level: "info",
		Outputs: []OutputConfig{
			{Driver: "file", Level: "warn", Options: map[string]any{"path": path}},
		},
	})
	require.NoError(t, err)

	order := l.Channel("order")
	order.Info("ignored")
	order.Warn("low stock", "sku", "A1")
	require.NoError(t, l.Close())

	f, err := os.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	var recs []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var m map[string]any
		require.NoError(t, json.Unmarshal(sc.Bytes(), &m), "not json: %s", sc.Text())
		recs = append(recs, m)
	}
	require.NoError(t, sc.Err())
	require.Len(t, recs, 1)
	assert.Equal(t, "WARN", recs[0]["level"])
	assert.Equal(t, "low stock", recs[0]["msg"])
	assert.Equal(t, "order", recs[0]["channel"])
	assert.Equal(t, "A1", recs[0]["sku"])
}
