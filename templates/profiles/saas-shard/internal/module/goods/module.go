// Package goods 是商品模块：商家管自己的商品。表 goods 在业务库里，每个业务库各有一张，按 tenant_id 分租户。
// 不叫 product：项目的说明用 go tool drugox module new product 演示怎么生成模块，会重名。
//
// 接口要登录后才能用，当前租户由 oauth 模块的鉴权从 token 里得到，所以依赖 oauth 模块。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 现在只有架子，还没有接口和命令。
package goods

import (
	"embed"
	"io/fs"

	"github.com/qq1060656096/drugox/app"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 goods 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "goods",
		Requires:     []string{"oauth"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
	}
}
