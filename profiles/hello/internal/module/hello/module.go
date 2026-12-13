// Package hello 是示例模块：GET /hello 返回翻译成当前语言的问候语。
// 新增模块时可以照着它写，也可以用 drugox module new 生成。
package hello

import (
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mhttpx"
)

// translations 是本模块的翻译文件，用 make lang 更新。
//
//go:embed translations
var translations embed.FS

// Module 返回 hello 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "hello",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		Routes: func(r chi.Router, _ *app.App) {
			r.Get("/hello", mhttpx.Handle(handleGet))
		},
	}
}
