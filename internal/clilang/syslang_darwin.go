package clilang

import (
	"context"
	"os/exec"
	"time"
)

// osLanguages 返回 macOS 设置（系统设置 → 通用 → 语言与地区）里的偏好语言，优先的在前。
// 不是从终端启动的进程常常没有 LANG，这时靠它识别系统语言。
func osLanguages() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
	if err != nil {
		return nil
	}
	return parseAppleLanguages(out)
}
