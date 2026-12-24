// Package tenants 是租户模块：管公共库的表 tenant（一行一个租户）和 business_database（业务库的登记），
// 负责注册租户，注册时给它分配一个业务库。模块不叫 tenant：tenant 是 drugox 的核心配置段，模块不能和它重名。
//
// 注册时要验验证码、建第一个账号，所以依赖 verification 和 account 模块。
// 配置段 tenants（config/config.yaml）：default_time_zone 是注册时没填时区用的时区。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 现在只有架子，还没有接口和命令。
package tenants

import (
	"embed"
	"io/fs"

	"github.com/qq1060656096/drugox/app"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 tenants 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "tenants",
		Requires:     []string{"verification", "account"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
	}
}
