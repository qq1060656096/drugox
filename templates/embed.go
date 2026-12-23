package templates

import (
	"embed"
	"io/fs"
)

// files 是内嵌的 profile 和模块样板。all: 前缀让 .gitignore 等以 . 开头的文件、_templates 目录也被嵌入。
//
//go:embed all:profiles all:module
var files embed.FS

// Profile 返回名为 name 的 profile：profiles/<name>/ 下的一份完整项目，根目录就是新项目的根目录。
// 没有这个 profile 时，返回的文件系统里打开任何文件都报不存在；有哪些 profile 见 Profiles。
func Profile(name string) fs.FS {
	sub, err := fs.Sub(files, ProfilesDir+"/"+name)
	if err != nil {
		return emptyFS{}
	}
	return sub
}

// Profiles 返回所有 profile 的名字：profiles/ 下的目录名，按字母顺序。
func Profiles() []string {
	// 目录是内嵌的，ReadDir 不会出错
	entries, _ := fs.ReadDir(files, ProfilesDir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// Module 返回模块样板所在的目录 module/，布局和项目一样：internal/module/product 是样板，
// migrations/default/ 是它的建表迁移；internal/infra/idbtest 给样板的数据层测试连库，只为了让样板在本仓库里能编译、能测试，不复制到项目。
func Module() fs.FS {
	// 目录名是合法的常量，fs.Sub 不会出错
	sub, _ := fs.Sub(files, ModuleDir)
	return sub
}

// emptyFS 是没有任何文件的文件系统。
type emptyFS struct{}

// Open 总是返回 fs.ErrNotExist。
func (emptyFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}
