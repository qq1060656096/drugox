// Command drugox 是 drugox 脚手架的命令行：drugox profile [list] 列出可用的项目模板，drugox new 用模板生成新项目，
// drugox module new 在项目里按样板生成模块，drugox migrate new 在项目的迁移目录里生成迁移文件，
// drugox lang 查看或设置 drugox 的语言，drugox version 打印版本。
//
// 安装：go install github.com/qq1060656096/drugox/cmd/drugox@latest
//
// # 语言
//
// drugox 支持英语和简体中文（en、zh-CN），按下面的顺序取第一个设置了的语言：
//
//  1. --lang 参数，只对一条命令生效：drugox new myshop --lang en；
//  2. DRUGOX_LANG 环境变量；
//  3. 用 drugox lang set zh-CN 保存的默认语言（drugox lang unset 删除），
//     存在用户配置目录下的 drugox/config.toml；
//  4. 系统语言：LC_ALL、LC_MESSAGES 或 LANG，macOS 和 Windows 上再看系统的语言设置；
//  5. 英语。
//
// drugox lang 显示当前使用的语言和它的来源。
//
// 用 drugox 生成的应用，自带命令的帮助和提示也按 2 到 5 决定语言（应用没有 --lang 参数），见 app 包的文档。
// 语言的选择在 internal/clilang 包里，两边共用。
package main

import (
	"os"

	"github.com/qq1060656096/drugox/cmd/drugox/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
