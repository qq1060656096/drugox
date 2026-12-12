// Package migrations 是项目的数据库迁移：每个子目录是 database 配置里的一个分组，单库只用 default。
// 各模块的迁移在同一个分组里排成一条序号线，文件名是 <序号>_<日期>_<名字>.<模块>.<驱动>.sql，
// 所有数据库通用的文件驱动写 _。新文件用 drugox migrate new <模块> <名字> 生成，规则见 mmigrate 包。
//
// cmd/app/main.go 把 FS 传给 app.Options 的 Migrations，由应用的 migrate up 命令执行，应用启动时不执行。
package migrations

import "embed"

// FS 是嵌入程序的迁移文件，根目录下每个子目录是一个分组。
//
//go:embed */*.sql
var FS embed.FS
