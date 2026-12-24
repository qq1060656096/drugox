// Package account 是账号模块：管公共库的表 tenant_account，也就是各个租户里的账号，按 tenant_id 分租户。
// 它没有自己的接口和命令，给别的模块用：注册租户（tenants 模块）时建第一个账号，登录（oauth 模块）时找账号。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 现在只有架子，还没有接口和命令。
package account

import (
	"embed"
	"io/fs"

	"github.com/qq1060656096/drugox/app"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 account 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "account",
		Translations: tr,
	}
}
