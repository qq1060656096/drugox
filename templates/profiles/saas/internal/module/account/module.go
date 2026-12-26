// Package account 是账号模块：管公共库的表 tenant_account，也就是各个租户里的账号，按 tenant_id 分租户。
// 它没有自己的接口和命令，给别的模块用：
//
//   - 找账号：NewUsecase 返回的 biz.AccountUsecase，登录（oauth 模块）时按登录名找，鉴权时按 id 找，
//     也能按一批 id 找（ListAccounts）；
//   - 建账号：txn 包的 CreateInternal，注册租户（tenants 模块）时在它的事务里建第一个账号；
//   - 停用、启用、删除账号：txn 包的 SetStatus、Delete，在调用方的事务里做；事务里查账号能不能用是 Enabled。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
package account

import (
	"embed"
	"errors"
	"io/fs"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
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

// NewUsecase 用应用的公共库创建找账号的 AccountUsecase，登录、鉴权的模块在自己的 Boot 里调用。
// 应用没配数据库时返回错误。
func NewUsecase(a *app.App) (*biz.AccountUsecase, error) {
	if a.DB == nil {
		return nil, errors.New("account: database must be configured (see config/config.yaml)")
	}
	d := data.NewData(idb.New(a.DB, data.Tenancy))
	return biz.NewAccountUsecase(data.NewAccountRepo(d)), nil
}
