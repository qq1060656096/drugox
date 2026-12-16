// Package templates 内嵌 drugox new 和 drugox module new 使用的项目骨架、模块样板和图书示例。
//
// project/ 是唯一的一份骨架，本身是 drugox module 里能编译、能测试的真代码，导入路径前缀是 ImportPath。
// 生成项目时按运行能力（数据库、缓存、队列、是否每个租户一个库）从里面挑文件，规则如下，生成器据此工作：
//
//   - 文本文件里的 ImportPath 换成新项目的 module 路径，占位词 AppPlaceholder、LibPlaceholder 换成项目名和库名。
//   - 以 .tmpl 结尾的文件用 text/template 渲染后去掉 .tmpl，字段见 drugox 命令行 cli 包的 projectData；
//     渲染结果只有空白时不生成这个文件（如不需要服务的项目没有 docker-compose.yml）。
//   - Go 文件开头的 //go:build 只用 drugox_tenant（每个租户一个库）和 drugox_mysql（MySQL）两个标签时，
//     生成器按项目的能力求值：为假时不复制，为真时复制并去掉这一行。用到别的标签的约束原样保留。
//     所以在本仓库里要用 -tags drugox_tenant、-tags drugox_mysql 各编译、测试一遍。
//   - internal/module/<模块>/ 下是模块：product 和 ticket 是 drugox module new 的样板，分别对应模板 crud
//     （TemplateModule）和 queue（QueueTemplateModule），只在 module new 时复制；book、bookimport、lending、notice
//     是图书示例的模块，只在 drugox new --example 时复制。
//     模块目录里的 _templates/ 不复制，放模块要合并进项目配置的片段（模板）：config.yaml 是模块的配置段，
//     topics.yaml、producers.yaml、consumers.yaml 是 queue 段里 main 连接的 topic、生产者和消费组。
//     drugox new 用它们渲染新项目的配置，module new 把渲染结果插进已有项目的 config/config.yaml。
//   - ticket 是 product 加上新建事件和消费者：两者共有的文件（biz、data、HTTP 和命令行入口、测试、迁移）
//     换掉模块名后要完全相同，改 product 时同样改 ticket，drugox 命令行的测试会检查。
//   - migrations/<分组>/ 下的迁移按文件名里的模块挑选：骨架只带队列需要的 mqueue（queue 分组，数据库队列时），
//     模块的迁移在 business 分组（BusinessGroup），只取项目数据库的那份（.sqlite.sql 或 .mysql.sql），
//     复制时按模块的注册顺序重新编号、日期换成当天。
//
// guides/ 是五个示例的启动和操作说明，渲染后插进新项目的 README。
//
// 模块样板和示例的数据层只通过 internal/infra/bizdb 读写业务库：单库项目是 business 分组的 default 连接，
// 多租户项目是 ctx 里租户的库 tenant_<id>，认不出租户时返回 bizdb.ErrUnknownTenant，不回退到其他库。
// 所以同一份模块代码在所有能力组合下都能用，drugox module new 不用知道项目选了哪些能力。
//
// # 修改骨架或示例
//
//  1. 改 project/ 里的代码，运行 go test ./templates/...，再加 -tags drugox_tenant、-tags drugox_mysql 各跑一遍
//     （MySQL 的数据层测试要设置 BIZDB_TEST_MYSQL_DSN，见 bizdbtest 包）。
//  2. 改了界面文字时更新模块的 translations/zh-CN.toml：生成的项目里用 make lang（go run ./cmd/app lang extract）提取，
//     在本仓库里可以先生成一个带这个模块的项目，提取后把译文抄回来。
//  3. 运行 go test ./cmd/drugox/... 和 go test -tags e2e ./cmd/drugox/...：端到端测试生成各种项目并编译、测试、运行。
package templates

// 骨架的约定，生成器和测试共用。
const (
	// ImportPath 是骨架里 Go 导入路径的前缀，生成时换成新项目的 module 路径。
	ImportPath = "github.com/qq1060656096/drugox/templates/project"
	// AppPlaceholder 是骨架里普通文件中的应用名占位词，生成时换成项目名。
	AppPlaceholder = "drugox-project"
	// LibPlaceholder 是不能带连字符的地方（如库名）的占位词，生成时换成项目名里的连字符换成下划线。
	LibPlaceholder = "drugox_project"
	// ModuleRoot 是模块所在的目录。
	ModuleRoot = "internal/module"
	// TemplateModule 是 drugox module new 默认模板 crud 的样板模块名。
	TemplateModule = "product"
	// QueueTemplateModule 是 drugox module new 模板 queue 的样板模块名。
	QueueTemplateModule = "ticket"
	// MetaDir 是模块目录里放配置片段的目录名，不复制到项目。
	MetaDir = "_templates"
	// MigrationsDir 是迁移目录，每个子目录是一个数据库分组。
	MigrationsDir = "migrations"
	// BusinessGroup 是业务库的分组，模块的迁移都在这里。
	BusinessGroup = "business"
	// QueueGroup 是数据库队列的分组，只有 mqueue 的迁移。
	QueueGroup = "queue"
	// QueueModule 是数据库队列的迁移在文件名里的模块。
	QueueModule = "mqueue"
	// Ext 是要渲染的模板文件的扩展名。
	Ext = ".tmpl"
	// GoMod 是 go.mod 的模板。
	GoMod = "go.mod" + Ext
	// MainFile 是注册模块的文件。
	MainFile = "cmd/app/main.go"
	// ConfigFile 是应用的配置文件。
	ConfigFile = "config/config.yaml"
	// QueueConnection 是骨架里消息队列连接的名字，模块的 topic、生产者和消费组都在它下面。
	QueueConnection = "main"
)
