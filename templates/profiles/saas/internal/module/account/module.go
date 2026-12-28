// Package account 是账号模块：管公共库的表 tenant_account，也就是各个租户里的账号，按 tenant_id 分租户。
// 它没有自己的接口和命令，给别的模块用：
//
// NewUsecase 返回的 biz.AccountUsecase 负责查询账号、创建内部账号、启停和删除账号。
// 注册租户和管理员工时，调用方的服务把同一事务的 ctx 传给参与写入的各个用例。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
package account

import (
	"embed"
	"errors"
	"io/fs"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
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

// NewUsecase 创建管理账号的 AccountUsecase，供其他模块在 Boot 里组装服务。
// 应用没配数据库时返回错误。
// 调用时传入已绑定公共库或公共库事务的 ctx。
func NewUsecase(a *app.App) (*biz.AccountUsecase, error) {
	if a.DB == nil {
		return nil, errors.New("account: database must be configured (see config/config.yaml)")
	}

	return biz.NewAccountUsecase(data.NewAccountRepo()), nil
}
