// Command app 是应用的入口，子命令见 go run ./cmd/app --help。
package main

import (
	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/hello/internal/module/hello"
)

// main 执行应用的命令行，注册的模块见 options。
func main() { app.Main(options()) }

// options 返回应用注册的模块，测试也用它。新增模块后在 Modules 里加上 <模块>.Module()；
// 模块按注册顺序启动，被依赖的模块要排在前面。
// 自带命令（serve、lang、version 等）都挂上：make run 用 serve，make lang 用 lang extract。
func options() app.Options {
	return app.Options{
		Modules: []app.Module{
			hello.Module(),
		},
	}
}
