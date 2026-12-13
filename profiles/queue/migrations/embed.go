// Package migrations 是项目的数据库迁移：每个子目录是 database 配置里的一个分组，default 存业务数据，queue 存消息和消费进度。
// 每个分组的迁移排成一条序号线，文件名是 <序号>_<日期>_<名字>.<模块>.<驱动>.sql，
// 所有数据库通用的文件驱动写 _。新文件用 drugox migrate new <模块> <名字> --group <分组> 生成，规则见 mmigrate 包。
//
// queue/ 里的第一个迁移建消息队列的表（模块是 mqueue，内容是 mqueue/database 包的 Schema("sqlite")），
// 已经执行过的迁移不要再改，drugox 升级后队列的表结构有变化时按它的说明新增迁移。
//
// cmd/app/main.go 把 FS 传给 app.Options 的 Migrations，由应用的 migrate up 命令执行（make migrate），应用启动时不执行。
package migrations

import "embed"

// FS 是嵌入程序的迁移文件，根目录下每个子目录是一个分组。
//
//go:embed */*.sql
var FS embed.FS
