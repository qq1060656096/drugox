package mlog

import (
	"fmt"
	"io"
	"log/slog"
	"os"
)

func init() {
	Register("console", consoleFactory)
}

// consoleOptions 是 console 驱动的参数。
type consoleOptions struct {
	// Stream 是输出流：stdout 或 stderr，默认 stdout。
	Stream string `mapstructure:"stream"`
}

// consoleFactory 创建写到标准输出或标准错误的 handler，默认 text 格式。
// 标准输出流不归日志管，所以 closer 为 nil。
func consoleFactory(cfg OutputConfig, opts *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
	w, err := consoleWriter(cfg.Options)
	if err != nil {
		return nil, nil, err
	}
	return newHandler(w, cfg.Format, formatText, opts), nil, nil
}

// consoleWriter 按参数选择输出流。
func consoleWriter(options map[string]any) (io.Writer, error) {
	o := consoleOptions{Stream: "stdout"}
	if err := decodeOptions(options, &o); err != nil {
		return nil, err
	}
	switch o.Stream {
	case "stdout":
		return os.Stdout, nil
	case "stderr":
		return os.Stderr, nil
	default:
		return nil, fmt.Errorf("invalid stream %q, want stdout or stderr", o.Stream)
	}
}
