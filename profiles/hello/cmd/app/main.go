// Command app 是应用的入口：serve 启动 HTTP 服务，其他子命令见 go run ./cmd/app --help。
package main

import (
	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/profiles/hello/internal/module/hello"
)

// main 执行应用的命令行，注册的模块见 options。
func main() { app.Main(options()) }

// options 返回应用注册的模块，测试也用它。新增模块后在 Modules 里加上 <模块>.Module()，模块按注册顺序启动。
// 要用数据库迁移时，按 drugox migrate new 的提示加上 Migrations。
func options() app.Options {
	return app.Options{
		Modules: []app.Module{hello.Module()},
	}
}
