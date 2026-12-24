// Package oauth 是登录模块：登录、续期、退出，管公共库的表 tenant_refresh_token；
// 别的模块的路由用它鉴权，从 token 里得到当前租户和账号。
//
// 登录时要找账号、看租户能不能用，所以依赖 account 和 tenants 模块。
// 配置段 oauth（config/config.yaml）：signing_secret 是 access token 的签名密钥，
// access_ttl、refresh_ttl 是 access token、refresh token 多久过期。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 现在只有架子，还没有接口和命令。
package oauth

import (
	"embed"
	"io/fs"

	"github.com/qq1060656096/drugox/app"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 oauth 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "oauth",
		Requires:     []string{"account", "tenants"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
	}
}
