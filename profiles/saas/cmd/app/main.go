// Command app 是应用的入口：serve 启动 HTTP 服务，queue consumer run 运行消费者，其他子命令见 go run ./cmd/app --help。
package main

import (
	"github.com/qq1060656096/drugox/app"
	_ "github.com/qq1060656096/drugox/mqueue/kafka" // Kafka 驱动：配置里 driver: kafka 的队列连接用它，app 只自带 database 驱动

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook"
	"github.com/qq1060656096/drugox/profiles/saas/migrations"
)

// main 执行应用的命令行，注册的模块和迁移见 options。
func main() { app.Main(options()) }

// options 返回应用注册的模块和数据库迁移，集成测试也用它。新增模块后在 Modules 里加上 <模块>.Module()，
// 模块按注册顺序启动；Migrations 是 migrations 目录嵌入的迁移文件，由 migrate up 执行。
// webhook、mail 是消息队列的示例模块，消费者和 topic 在 config/config.yaml 的 queue 段里一一声明。
func options() app.Options {
	return app.Options{
		Modules:    []app.Module{article.Module(), webhook.Module(), mail.Module()},
		Migrations: migrations.FS,
	}
}
