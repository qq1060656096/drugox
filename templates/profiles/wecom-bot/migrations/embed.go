// Package migrations 是项目的数据库迁移：每个子目录是 database 配置里的一个分组，目录名就是分组名。
// default/ 是业务库，go tool drugox module new 生成的模块的表在这里；queue/ 是数据库队列的消息和消费进度
// （用数据库队列时才有）；database 配置里有别的分组时，它的迁移放在同名的子目录里。
// 每个分组的迁移排成一条序号线，文件名是 <序号>_<日期>_<名字>.<模块>.<驱动>.sql，规则见 mmigrate 包。
// go tool drugox module new 生成模块时把它的建表迁移接在所在分组的后面；以后改表用
// go tool drugox migrate new <模块> <名字> 新增迁移，已经执行过的迁移不要再改。
//
// cmd/app/main.go 把 FS 传给 app.Options 的 Migrations，由应用的 migrate up 命令执行（make init），应用启动时不执行。
package migrations

import "embed"

// FS 是嵌入程序的迁移文件，根目录下每个子目录是一个分组。
// 用 * 而不是 */*.sql：刚生成的项目还没有迁移，*/*.sql 匹配不到文件时编译失败；根目录下的 Go 文件迁移时忽略。
//
//go:embed *
var FS embed.FS
