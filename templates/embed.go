package templates

import (
	"embed"
	"io/fs"
)

// files 是内嵌的骨架。all: 前缀让 .gitignore 等以 . 开头的文件、_templates 目录也被嵌入。
//
//go:embed all:project
var files embed.FS

// Project 返回项目骨架 project/ 的文件，根目录就是新项目的根目录。
func Project() fs.FS {
	// 目录名是合法的常量，fs.Sub 不会出错
	sub, _ := fs.Sub(files, "project")
	return sub
}
