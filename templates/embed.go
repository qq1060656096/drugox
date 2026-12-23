package templates

import (
	"embed"
	"io/fs"
)

// files 是内嵌的骨架和示例说明。all: 前缀让 .gitignore 等以 . 开头的文件、_templates 目录也被嵌入。
//
//go:embed all:project guides
var files embed.FS

// Project 返回项目骨架 project/ 的文件，根目录就是新项目的根目录。
func Project() fs.FS {
	// 目录名是合法的常量，fs.Sub 不会出错
	sub, _ := fs.Sub(files, "project")
	return sub
}

// Guides 返回图书示例的说明 guides/：带示例的 profile 每个两份，<profile>.md（中文）和 <profile>.en.md（英文），
// 都是 text/template 模板，渲染后插进项目 README 的「示例」一节。
func Guides() fs.FS {
	sub, _ := fs.Sub(files, "guides")
	return sub
}
