// Command app 是应用的入口，子命令见 go run ./cmd/app --help。
package main

import (
	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification"
	"github.com/qq1060656096/drugox/templates/profiles/saas/migrations"
)

// main 执行应用的命令行，注册的模块和迁移见 options。
func main() { app.Main(options()) }

// options 返回应用注册的模块和数据库迁移，测试也用它。go tool drugox module new 生成模块后会在 Modules 里
// 加上 <模块>.Module()；模块按注册顺序启动，被依赖的模块要排在前面。
// Migrations 是 migrations 目录嵌入的迁移文件，由 migrate up 执行（make init）。
// 自带命令（serve、migrate、queue 等）默认都挂上；只有命令的应用可以用 BuiltinCommands 只留需要的，如 []string{"version"}。
func options() app.Options {
	return app.Options{
		Modules: []app.Module{
			verification.Module(),
			account.Module(),
			tenants.Module(),
			oauth.Module(),
			roles.Module(),
			employees.Module(),
			apps.Module(),
			goods.Module(),
		},
		PrepareConnections: idb.PrepareConnections,
		Migrations:         migrations.FS,
		PrepareMigrations:  tenants.PrepareMigrations,
	}
}
