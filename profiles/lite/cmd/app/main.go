// Command app 是应用的入口：serve 启动 HTTP 服务，其他子命令见 go run ./cmd/app --help。
package main

import (
	"github.com/qq1060656096/drugox/app"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 SQLite 驱动

	"github.com/qq1060656096/drugox/profiles/lite/internal/module/article"
	"github.com/qq1060656096/drugox/profiles/lite/migrations"
)

// main 执行应用的命令行，注册的模块和迁移见 options。
func main() { app.Main(options()) }

// options 返回应用注册的模块和数据库迁移，集成测试也用它。新增模块后在 Modules 里加上 <模块>.Module()，
// 模块按注册顺序启动；Migrations 是 migrations 目录嵌入的迁移文件，由 migrate up 执行。
func options() app.Options {
	return app.Options{
		Modules:    []app.Module{article.Module()},
		Migrations: migrations.FS,
	}
}
