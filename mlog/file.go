package mlog

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"gopkg.in/natefinch/lumberjack.v2"
)

func init() {
	Register("file", fileFactory)
}

// fileOptions 是 file 驱动的参数。
type fileOptions struct {
	// Path 是日志文件路径，必填，目录不存在时自动创建。
	Path string `mapstructure:"path"`
	// MaxSize 是单个文件的最大大小（MB），超过后切分，默认 100。
	MaxSize int `mapstructure:"max_size"`
	// MaxBackups 是保留的旧文件个数，默认 10。
	MaxBackups int `mapstructure:"max_backups"`
	// MaxAge 是旧文件保留的天数，默认 30。
	MaxAge int `mapstructure:"max_age"`
	// Compress 表示是否用 gzip 压缩旧文件，默认 true。
	Compress bool `mapstructure:"compress"`
}

// fileFactory 创建写到文件、按大小切分的 handler，默认 json 格式。
func fileFactory(cfg OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
	w, err := fileWriter(cfg.Options)
	if err != nil {
		return nil, nil, err
	}
	return newHandler(w, cfg.Format, formatJSON, opts), w, nil
}

// fileWriter 按参数创建 lumberjack.Logger，并确保日志目录存在。
func fileWriter(options map[string]any) (*lumberjack.Logger, error) {
	o := fileOptions{MaxSize: 100, MaxBackups: 10, MaxAge: 30, Compress: true}
	if err := decodeOptions(options, &o); err != nil {
		return nil, err
	}
	if o.Path == "" {
		return nil, errors.New("path is required")
	}
	if err := os.MkdirAll(filepath.Dir(o.Path), 0o755); err != nil {
		return nil, err
	}
	return &lumberjack.Logger{
		Filename:   o.Path,
		MaxSize:    o.MaxSize,
		MaxBackups: o.MaxBackups,
		MaxAge:     o.MaxAge,
		Compress:   o.Compress,
	}, nil
}
