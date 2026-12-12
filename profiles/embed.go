package profiles

import "embed"

// FS 是内嵌的全部 profile：根目录下每个含 profile.yaml 的子目录是一个 profile。
// * 匹配本目录的所有条目，新增 profile 不用改这一行（本包的 Go 源文件也会被嵌入，List 会跳过它们）；
// all: 前缀让 .gitignore、.env.example 等以 . 或 _ 开头的文件也被嵌入。
//
//go:embed all:*
var FS embed.FS
