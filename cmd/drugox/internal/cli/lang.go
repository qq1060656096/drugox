package cli

import (
	"context"
	"embed"
	"io/fs"
	"strings"

	"github.com/qq1060656096/drugox/internal/clilang"
)

// translationFiles 是命令行的翻译文件，每种语言一个 translations/<语言>.toml。
// 先把 profile.yaml 的说明生成带字面量的 mlang.T 调用，再统一提取翻译。
//
//go:generate go run ./internal/profilegen
//go:generate go run github.com/qq1060656096/drugox/internal/langupdate
//go:embed translations
var translationFiles embed.FS

// newLangContext 返回一个 context，mlang.T 等函数在其中用内嵌的翻译翻成 lang。
// 语言的选择（clilang.Select）和 cobra 帮助文字的翻译在 clilang 包里，应用自带的命令也用它。
func newLangContext(lang string) (context.Context, error) {
	// 路径是合法的常量，embed.FS 也没有自己的 Sub 方法，fs.Sub 不会出错
	files, _ := fs.Sub(translationFiles, "translations")
	return clilang.NewContext(lang, files)
}

// supportedList 返回提示里用的支持语言列表，如 "en, zh-CN"。
func supportedList() string { return strings.Join(clilang.Supported, ", ") }
