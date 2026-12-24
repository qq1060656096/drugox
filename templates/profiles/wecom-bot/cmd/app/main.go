// Command app 是应用的入口，子命令见 go run ./cmd/app --help。
package main

import (
	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/module/bot"
)

// main 执行应用的命令行，注册的模块见 options。
func main() { app.Main(options()) }

// options 返回应用注册的模块，测试也用它。新增模块后在 Modules 里加上 <模块>.Module()；
// 模块按注册顺序启动，被依赖的模块要排在前面。
func options() app.Options {
	return app.Options{
		Modules: []app.Module{
			bot.Module(),
		},
		// 只挂用得上的自带命令：这个项目没有 HTTP 服务、数据库和队列，serve、route、migrate、queue 等都用不上。
		// 以后加了 HTTP 接口或后台任务，在这里加上 serve、route 或 job
		BuiltinCommands: []string{"lang", "config", "module", "version", "completion"},
	}
}
