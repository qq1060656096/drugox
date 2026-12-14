//go:build !darwin && !windows

package clilang

// osLanguages 什么都不返回：macOS 和 Windows 以外的系统，系统语言就是 locale 环境变量（见 localeLanguages）。
func osLanguages() []string { return nil }
