package mhttpx

import (
	"embed"
	"io/fs"
)

// translations 是 mhttpx 自带的翻译文件。
//
//go:embed translations
var translations embed.FS

// TranslationsFS 返回 mhttpx 自带的翻译文件，根目录下直接是 <语言>.toml（如 zh-CN.toml），
// 可以直接交给 mlang.Translator.Load。要最先加载它，模块和项目的翻译才能覆盖。
func TranslationsFS() fs.FS {
	sub, _ := fs.Sub(translations, "translations") // 目录名是合法路径，不会出错
	return sub
}
