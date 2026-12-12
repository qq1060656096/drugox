package mlog

import (
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsoleWriter(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]any
		want    io.Writer
		wantMsg string
	}{
		{name: "default stdout", want: os.Stdout},
		{name: "stdout", options: map[string]any{"stream": "stdout"}, want: os.Stdout},
		{name: "stderr", options: map[string]any{"stream": "stderr"}, want: os.Stderr},
		{name: "invalid stream", options: map[string]any{"stream": "stdin"}, wantMsg: `invalid stream "stdin"`},
		{name: "unknown option", options: map[string]any{"color": true}, wantMsg: "decode options"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, err := consoleWriter(tt.options)
			if tt.wantMsg != "" {
				assert.ErrorContains(t, err, tt.wantMsg)
				return
			}
			require.NoError(t, err)
			assert.Same(t, tt.want, w)
		})
	}
}

func TestConsoleFactory(t *testing.T) {
	tests := []struct {
		name   string
		format string
		want   slog.Handler
	}{
		{name: "default text", want: &slog.TextHandler{}},
		{name: "text", format: "text", want: &slog.TextHandler{}},
		{name: "json", format: "json", want: &slog.JSONHandler{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, closer, err := consoleFactory(OutputConfig{Driver: "console", Format: tt.format}, &slog.HandlerOptions{})
			require.NoError(t, err)
			assert.IsType(t, tt.want, h)
			assert.Nil(t, closer, "console must not close stdout or stderr")
		})
	}
}
