// Package apps 是应用模块：平台把功能打包成一个个应用，租户开通了才能用。管公共库的表 app（应用）、
// app_dependency（应用依赖哪些应用）和 tenant_app（哪家租户开通了哪个应用，按 tenant_id 分租户）。
// 模块不叫 app：app 是 drugox 的核心配置段，模块不能和它重名。
//
//   - 租户用的接口：GET /tenant/app-store 看商店，POST /tenant/app-store/{code}/install 安装免费应用，
//     GET /tenant/installed-apps 看开通了哪些，enable、disable 启用停用。都要登录；安装、启用、停用只有管理员能调。
//   - 平台用的命令 apps：建应用、加依赖、上架停售停用，给租户开通（收费应用只能这样开通）、设到期时间。
//     项目没有平台账号，平台的操作只做成命令。
//   - 拦接口：别的模块用 RequireApp 要求租户能用某个应用。
//
// # 要求开通了应用
//
// 别的模块的接口要开通了应用才能用时，Requires 写上 oauth 和 apps，Boot 里取两个中间件，Routes 里先挂登录、
// 再挂应用，再注册路由：
//
//	Requires: []string{"oauth", "apps"},
//	Boot: func(_ context.Context, a *app.App) (err error) {
//		// 组装 h
//		if requireLogin, err = oauth.RequireLogin(a); err != nil {
//			return err
//		}
//		requireShop, err = apps.RequireApp(a, "shop") // shop 是应用的编码
//		return err
//	},
//	Routes: func(r chi.Router, _ *app.App) {
//		r.Use(requireLogin, requireShop)
//		h.Routes(r)
//	},
//
// 依赖 oauth 模块（接口要登录）、roles 模块（开通、启停只给管理员）和 tenants 模块（命令按编号找租户）。没有配置段。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。在 Boot 和 RequireApp 里按 data → biz → service 组装。
package apps

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
)

// moduleName 是模块名。
const moduleName = "apps"

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 apps 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		appService    *service.AppService
		subscriptions *service.SubscriptionService
		requireLogin  func(http.Handler) http.Handler
		requireAdmin  func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         moduleName,
		Requires:     []string{"tenants", "oauth", "roles"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) (err error) {
			d, err := newData(a)
			if err != nil {
				return err
			}
			if subscriptions, err = newSubscriptionService(a, d); err != nil {
				return err
			}
			appService = service.NewAppService(biz.NewAppUsecase(data.NewAppRepo(d)))
			if requireLogin, err = oauth.RequireLogin(a); err != nil {
				return err
			}
			requireAdmin, err = roles.RequireAdmin(a)
			return err
		},
		Routes: func(r chi.Router, _ *app.App) {
			r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录
			entry.NewHTTP(subscriptions, requireAdmin).Routes(r)
		},
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(lctx,
				func() *service.AppService { return appService },
				func() *service.SubscriptionService { return subscriptions })}
		},
	}
}

// RequireApp 返回要求当前租户能用应用 code 的中间件，挂在 oauth.RequireLogin 后面，写法见包文档；
// 它做什么、没过时响应什么见 entry.Require。没配数据库时返回错误。
func RequireApp(a *app.App, code string) (func(http.Handler) http.Handler, error) {
	d, err := newData(a)
	if err != nil {
		return nil, err
	}
	subscriptions, err := newSubscriptionService(a, d)
	if err != nil {
		return nil, err
	}
	return entry.Require(subscriptions, code), nil
}

// newData 返回本模块在应用公共库上的数据源。
func newData(a *app.App) (*data.Data, error) {
	if a.DB == nil {
		return nil, errors.New("apps: database must be configured (see config/config.yaml)")
	}
	return data.NewData(idb.New(a.DB, data.Tenancy)), nil
}

// newSubscriptionService 组装开通应用的应用层。按编号找租户用 tenants 模块的，不直接查它的表。
func newSubscriptionService(a *app.App, d *data.Data) (*service.SubscriptionService, error) {
	tenantUC, err := tenants.NewUsecase(a)
	if err != nil {
		return nil, err
	}
	return service.NewSubscriptionService(
		biz.NewSubscriptionUsecase(data.NewAppRepo(d), data.NewSubscriptionRepo(d), tenantUC)), nil
}
