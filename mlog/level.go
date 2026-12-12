package mlog

import (
	"log/slog"
	"strings"
)

// Severity 返回 l 对应的 RFC 5424 严重程度：error 是 3、warn 是 4、info 是 6、debug 是 7，
// 写 syslog 等按严重程度区分写入方式的驱动时使用。
// 介于两个级别之间的值按较低的那个算，如 info+1 是 6；比 error 高的也是 3。
func Severity(l slog.Level) int {
	switch {
	case l >= slog.LevelError:
		return 3
	case l >= slog.LevelWarn:
		return 4
	case l >= slog.LevelInfo:
		return 6
	default:
		return 7
	}
}

// parseLevel 解析级别：debug、info、warn、error，不区分大小写，warn 也可以写成 warning，
// 可以带偏移，如 info+2、error-1。s 为空时返回 def。
func parseLevel(s string, def slog.Level) (slog.Level, error) {
	if s == "" {
		return def, nil
	}
	const warning = "warning"
	if len(s) >= len(warning) && strings.EqualFold(s[:len(warning)], warning) {
		s = "warn" + s[len(warning):]
	}
	var l slog.Level
	err := l.UnmarshalText([]byte(s))
	return l, err
}
