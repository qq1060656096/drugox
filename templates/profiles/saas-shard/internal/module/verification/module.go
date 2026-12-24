// Package verification 是验证码模块：给手机号发验证码、验验证码，管公共库的表 verification_code，数据不分租户。
// 注册租户（tenants 模块）时用它确认手机号是本人的。
//
// 配置段 verification（config/config.yaml）：overseas_codes 是允许发验证码的境外区号。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 现在只有架子，还没有接口和命令。
package verification

import (
	"embed"
	"io/fs"

	"github.com/qq1060656096/drugox/app"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 verification 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "verification",
		Translations: tr,
	}
}
