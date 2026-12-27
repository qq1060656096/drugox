// Package roles 是角色模块：管公共库的表 tenant_role（租户的角色）和 tenant_account_role（账号分了哪些角色），
// 按 tenant_id 分租户。
//
// 角色有系统角色和自定义角色：系统角色是管理员（编码 admin），只有它现在控制接口；自定义角色能建、能分给员工，
// 暂时不控制任何接口。
//
//   - 租户管理员用的接口：GET、POST /tenant/roles，GET、PUT、DELETE /tenant/roles/{id}。都要登录，而且只有管理员能调。
//   - 拦接口：别的模块用 RequireAdmin 要求只有管理员能调。
//   - 事务里建系统角色、分角色：txn 包，注册租户、管员工时用。
//   - 查账号的角色：NewUsecase 返回的 biz.RoleUsecase。
//
// # 要求管理员
//
// 别的模块的接口只给管理员时，Requires 写上 oauth 和 roles，Boot 里取两个中间件，Routes 里先挂登录、
// 再挂管理员，再注册路由：
//
//	Requires: []string{"oauth", "roles"},
//	Boot: func(_ context.Context, a *app.App) (err error) {
//		// 组装 h
//		if requireLogin, err = oauth.RequireLogin(a); err != nil {
//			return err
//		}
//		requireAdmin, err = roles.RequireAdmin(a)
//		return err
//	},
//	Routes: func(r chi.Router, a *app.App) {
//		r.Use(iscope.Middleware(a.DB))
//		r.Use(requireLogin, requireAdmin)
//		h.Routes(r)
//	},
//
// 依赖 oauth 模块（接口要登录）。没有命令和配置段。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。在 Boot 和 NewUsecase 里按 data → biz → service 组装。
package roles

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/service"
)

// moduleName 是模块名。
const moduleName = "roles"

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 roles 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		h            *entry.HTTP
		requireLogin func(http.Handler) http.Handler
		requireAdmin func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         moduleName,
		Requires:     []string{"oauth"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			svc, err := newService(a)
			if err != nil {
				return err
			}
			if requireLogin, err = oauth.RequireLogin(a); err != nil {
				return err
			}
			requireAdmin = entry.RequireAdmin(svc)
			h = entry.NewHTTP(svc)
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(iscope.Middleware(a.DB))
			r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录，而且要是管理员
			r.Use(requireAdmin)
			h.Routes(r)
		},
	}
}

// NewUsecase 用应用的公共库创建角色的 RoleUsecase，别的模块要查账号的角色时在自己的 Boot 里调用。
// 应用没配数据库时返回错误。
// 调用时由服务在 ctx 中传入公共库作用域。
func NewUsecase(a *app.App) (*biz.RoleUsecase, error) {
	if a.DB == nil {
		return nil, errors.New("roles: database must be configured (see config/config.yaml)")
	}

	repo := service.WithRoleDeleteTransaction(data.NewRoleRepo())
	return biz.NewRoleUsecase(repo), nil
}

// RequireAdmin 返回只让当前租户的管理员通过的中间件，挂在 oauth.RequireLogin 后面，写法见包文档；
// 它做什么、没过时响应什么见 entry.RequireAdmin。没配数据库时返回错误。
func RequireAdmin(a *app.App) (func(http.Handler) http.Handler, error) {
	svc, err := newService(a)
	if err != nil {
		return nil, err
	}
	return entry.RequireAdmin(svc), nil
}

// newService 组装本模块的应用层。
func newService(a *app.App) (*service.RoleService, error) {
	uc, err := NewUsecase(a)
	if err != nil {
		return nil, err
	}
	return service.NewRoleService(uc), nil
}
