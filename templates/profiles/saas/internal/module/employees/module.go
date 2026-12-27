// Package employees 是员工模块：管公共库的表 tenant_employee（租户的员工资料），按 tenant_id 分租户。建员工时同时建
// 他的登录账号，员工能用它登录；账号归 account 模块管，角色归 roles 模块管。
//
//   - 租户管理员用的接口：GET、POST /tenant/employees，GET、PUT、DELETE /tenant/employees/{id}，
//     POST /tenant/employees/{id}/disable、/enable，PUT /tenant/employees/{id}/roles。都要登录，而且只有管理员能调。
//   - 注册租户时，注册服务用 biz.EmployeeUsecase.CreateForAccount 创建第一个管理员的员工资料。
//
// 停用、删除、改角色不能对自己做，事务里还要复查操作人仍是管理员、账号启用，所以一家至少剩一个管理员。
// 本模块不改密码：密码只在建员工时给。
//
// 依赖 oauth 模块（接口要登录）和 roles 模块（要管理员）。没有命令和配置段。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。在 Boot 里按 data → biz → service 组装。
package employees

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	oauthbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	oauthdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles"
)

// moduleName 是模块名。
const moduleName = "employees"

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 employees 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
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
		Requires:     []string{"oauth", "roles"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil {
				return errors.New("employees: database must be configured (see config/config.yaml)")
			}
			accounts, err := account.NewUsecase(a)
			if err != nil {
				return err
			}
			roleUsecase, err := roles.NewUsecase(a)
			if err != nil {
				return err
			}
			if requireLogin, err = oauth.RequireLogin(a); err != nil {
				return err
			}
			if requireAdmin, err = roles.RequireAdmin(a); err != nil {
				return err
			}

			repo := data.NewEmployeeRepo()
			uc := biz.NewEmployeeUsecase(repo)
			sessions := oauthbiz.NewSessionUsecase(oauthdata.NewSessionRepo())
			h = entry.NewHTTP(service.NewEmployeeService(uc, accounts, roleUsecase, sessions))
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
