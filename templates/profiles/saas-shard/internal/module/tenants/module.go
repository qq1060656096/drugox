// Package tenants 是租户模块：管公共库的表 tenant（一行一个租户）和 business_database（业务库的登记）。
// 模块不叫 tenant：tenant 是 drugox 的核心配置段，模块不能和它重名。
//
//   - 查租户：别的模块用 NewUsecase 按编号、按 ID 查租户，再用 biz.Tenant 的 Usable 判断能不能用。
//   - 登记业务库：命令 tenants database add/list/open/close，登记配置里的业务库，决定哪些库收新租户。
//
// 注册租户、注册时分配业务库的接口还没写，它要验验证码、建第一个账号，所以先声明了依赖 verification 和 account 模块；
// 配置段 tenants（config/config.yaml）的 default_time_zone 也是给它用的，现在还没读。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
package tenants

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants/service"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// errNoDatabase 表示应用没有配置数据库。
var errNoDatabase = errors.New("tenants: database must be configured (see config/config.yaml)")

// Module 返回 tenants 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var databases *service.DatabaseService
	return app.Module{
		Name:         "tenants",
		Requires:     []string{"verification", "account"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil {
				return errNoDatabase
			}
			configured := func() ([]string, error) { return idb.Databases(a.DB) }
			repo := data.NewDatabaseRepo(data.NewData(a.DB.MustDefault()))
			databases = service.NewDatabaseService(biz.NewDatabaseUsecase(repo, configured))
			return nil
		},
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(lctx, func() *service.DatabaseService { return databases })}
		},
	}
}

// NewUsecase 用应用的公共库创建查租户的业务规则 TenantUsecase。
// 其他模块用它查租户，如登录按编号查、鉴权按 token 里的 ID 查；能不能用由它们调 biz.Tenant 的 Usable 判断。
func NewUsecase(a *app.App) (*biz.TenantUsecase, error) {
	if a.DB == nil {
		return nil, errNoDatabase
	}
	return biz.NewTenantUsecase(data.NewTenantRepo(data.NewData(a.DB.MustDefault()))), nil
}
