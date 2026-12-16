package mlog

import (
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigValidate(t *testing.T) {
	console := OutputConfig{Driver: "console"}

	tests := []struct {
		name    string
		cfg     Config
		wantErr []error
		wantMsg []string
	}{
		{name: "minimal", cfg: Config{Outputs: []OutputConfig{console}}},
		{
			name: "full",
			cfg: Config{Level: "debug", Outputs: []OutputConfig{
				{Driver: "console", Format: "text"},
				{Driver: "file", Level: "WARN", Format: "json", Options: map[string]any{"path": "app.log"}},
			}},
		},
		{name: "level offset", cfg: Config{Level: "info+2", Outputs: []OutputConfig{console}}},
		{name: "no outputs", cfg: Config{Level: "info"}, wantErr: []error{ErrNoOutputs}},
		{
			name:    "invalid global level",
			cfg:     Config{Level: "verbose", Outputs: []OutputConfig{console}},
			wantErr: []error{ErrInvalidLevel},
			wantMsg: []string{`log.level: mlog: invalid level "verbose"`},
		},
		{
			name:    "invalid output level",
			cfg:     Config{Outputs: []OutputConfig{console, {Driver: "console", Level: "trace"}}},
			wantErr: []error{ErrInvalidLevel},
			wantMsg: []string{`log.outputs[1].level: mlog: invalid level "trace"`},
		},
		{
			name:    "invalid format",
			cfg:     Config{Outputs: []OutputConfig{{Driver: "console", Format: "xml"}}},
			wantErr: []error{ErrInvalidFormat},
			wantMsg: []string{`log.outputs[0].format: mlog: invalid format "xml"`},
		},
		{
			name:    "unknown driver",
			cfg:     Config{Outputs: []OutputConfig{{Driver: "syslog"}}},
			wantErr: []error{ErrUnknownDriver},
			wantMsg: []string{`log.outputs[0].driver: mlog: unknown driver "syslog"`},
		},
		{
			name:    "empty driver",
			cfg:     Config{Outputs: []OutputConfig{{}}},
			wantErr: []error{ErrUnknownDriver},
			wantMsg: []string{`log.outputs[0].driver: mlog: unknown driver ""`},
		},
		{
			name: "all errors reported",
			cfg: Config{Level: "bad", Outputs: []OutputConfig{
				console,
				{Driver: "nope", Level: "bad", Format: "yaml"},
			}},
			wantErr: []error{ErrInvalidLevel, ErrUnknownDriver, ErrInvalidFormat},
			wantMsg: []string{
				`log.level: mlog: invalid level "bad"`,
				`log.outputs[1].driver: mlog: unknown driver "nope"`,
				`log.outputs[1].level: mlog: invalid level "bad"`,
				`log.outputs[1].format: mlog: invalid format "yaml"`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range tt.wantErr {
				assert.ErrorIs(t, err, want)
			}
			for _, msg := range tt.wantMsg {
				assert.ErrorContains(t, err, msg)
			}
		})
	}
}

func TestConfigDecode(t *testing.T) {
	// 模拟 mconfig 包从 YAML 解出来的 map：驱动参数都进 Options
	raw := map[string]any{
		"level": "info",
		"outputs": []any{
			map[string]any{"driver": "console", "format": "text", "stream": "stdout"},
			map[string]any{
				"driver": "file", "level": "warn", "format": "json", "priority": 10, "add_source": true,
				"path": "runtime/logs/app.log", "max_size": 100, "compress": true,
			},
		},
	}
	var cfg Config
	require.NoError(t, mapstructure.Decode(raw, &cfg))

	want := Config{
		Level: "info",
		Outputs: []OutputConfig{
			{Driver: "console", Format: "text", Options: map[string]any{"stream": "stdout"}},
			{
				Driver: "file", Level: "warn", Format: "json", Priority: 10, AddSource: true,
				Options: map[string]any{"path": "runtime/logs/app.log", "max_size": 100, "compress": true},
			},
		},
	}
	assert.Equal(t, want, cfg)
	assert.NoError(t, cfg.Validate())
}

// TestDecodeOptionsNotPointer 验证 decodeOptions 的目标不是指针时返回 mapstructure 的错误，不会 panic。
func TestDecodeOptionsNotPointer(t *testing.T) {
	var out struct {
		Path string `mapstructure:"path"`
	}
	err := decodeOptions(map[string]any{"path": "app.log"}, out)
	assert.EqualError(t, err, "result must be a pointer")
	assert.Empty(t, out.Path)
}
