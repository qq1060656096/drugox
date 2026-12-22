// Package templates 内嵌 drugox new 和 drugox module new 使用的项目骨架、模块样板和图书示例。
//
// project/ 是唯一的一份骨架，本身是 drugox module 里能编译、能测试的真代码，导入路径前缀是 ImportPath。
// 生成项目时按运行能力（数据库、缓存、队列、有没有租户库）从里面挑文件，规则如下，生成器据此工作：
//
//   - 文本文件里的 ImportPath 换成新项目的 module 路径，占位词 AppPlaceholder、LibPlaceholder 换成项目名和库名。
//   - 以 .tmpl 结尾的文件用 text/template 渲染后去掉 .tmpl，字段见 drugox 命令行 cli 包的 projectData；
//     渲染结果只有空白时不生成这个文件（如不需要服务的项目没有 docker-compose.yml）。
//   - Go 文件开头的 //go:build 只用选数据库的标签 drugox_mysql、drugox_postgres、drugox_sqlserver、drugox_oracle 时，
//     生成器按项目的数据库求值：为假时不复制，为真时复制并去掉这一行。用到别的标签的约束原样保留。
//     都不带这些标签时是 SQLite，SQLite 的文件写成 !drugox_mysql && !drugox_postgres && !drugox_sqlserver && !drugox_oracle。
//     所以在本仓库里要用每个标签再编译、测试一遍。
//   - internal/module/<模块>/ 下是模块：product 是 drugox module new 的样板（SampleModule），只在 module new 时复制；
//     book、bookimport、lending、notice、legacy、loanpoints 是图书示例的模块，只在 drugox new --example 时复制。
//     模块目录里的 _templates/ 不复制，放模块要合并进项目配置的片段（模板）：config.yaml 是模块的配置段，
//     topics.yaml、producers.yaml、consumers.yaml 是 queue 段里 main 连接的 topic、生产者和消费组。
//     drugox new 用它们渲染新项目的配置，module new 先处理功能标记再渲染，把结果插进已有项目的 config/config.yaml。
//   - migrations/<分组>/ 下的迁移按文件名里的模块挑选：骨架只带队列需要的 mqueue（queue 分组，数据库队列时）；
//     模块的迁移都放在 business 分组（BusinessGroup），只取项目数据库的那份（.sqlite.sql、.mysql.sql、.postgres.sql、
//     .sqlserver.sql 或 .oracle.sql），复制到模块的租户方式对应的分组（多库多租户是 TenantGroup，其他是 BusinessGroup），
//     按模块的注册顺序重新编号、日期换成当天。
//
// # 功能标记
//
// 模块的可选功能（Features）用标记写在样板和示例的源码里，生成时按打开的功能留下或去掉：
// module new 打开 crud，再按 --with-queue、--with-job、--with-tenant-rows、--with-tenant-dbs 打开对应的功能，http 按项目
// 发布的程序有没有 serve（cmd/app/main.go 的 BuiltinCommands）打开；--consume 时只打开 consume。图书示例只按 tenant_dbs（saas）。
// 标记写在行注释里（Go 是 //，SQL 是 --，TOML、YAML 是 #，注释符号后可以有一个空格），条件的写法同 //go:build：
//
//	//drugox:file queue                    第一行：条件为假时不生成这个文件
//	//drugox:if tenant_rows || tenant_dbs  条件为真时留下到下一个标记之间的行
//	//drugox:elif job
//	//drugox:else
//	//drugox:end
//
// 块可以嵌套。标记行本身都去掉，去掉后多出来的连续空行合并成一行。源码就是打开 SourceFeatures 时生成的样子：
// 这些功能的代码是正常的代码，在本仓库里编译、测试；源码里条件为假的那段（如 tenant_dbs 的代码）每行用注释符号
// 注释掉，生成时选中它就去掉一层注释符号（外层的段注释掉时，里面的段也只多注释一层）。只有某个功能用到的 import
// 也要放进标记里，否则生成的代码有多余的 import。注释掉的代码只在生成的项目里编译，drugox 命令行的单元测试
// （TestSourceMarkers）检查标记的写法，端到端测试生成各种组合编译、测试。
//
// Go 文件里的 //drugox: 标记不要写在文档注释里，也不要紧挨着文档注释：gofmt 会把紧挨着的 //drugox: 行挪到注释末尾。
// 标记和文档注释之间空一行；注释掉的段里的文档注释写成 // // 开头。包文档必须紧挨着 package，要分两种写时，
// 标记写成 // drugox:if（// 后面有空格），gofmt 把它当成普通的注释文字，不会挪动，见样板的 entry/doc.go。
//
// guides/ 是六个示例的启动和操作说明，渲染后插进新项目的 README。
//
// 模块样板和示例的数据层只通过 internal/infra/bizdb 读写业务库，按 data 包里的常量 Tenancy 选库：
// 不分租户和单库多租户是共享业务库，多库多租户是 ctx 里租户的库 tenant_<id>，认不出租户时返回
// bizdb.ErrUnknownTenant，不回退到别的租户的数据。
//
// # 修改骨架或示例
//
//  1. 改 project/ 里的代码，运行 go test ./templates/...，再分别加 -tags drugox_mysql、drugox_postgres、
//     drugox_sqlserver、drugox_oracle 跑一遍（连数据库的数据层测试要设置 BIZDB_TEST_<数据库>_DSN，见 bizdbtest 包）。
//  2. 改了界面文字时更新模块的 translations/zh-CN.toml：生成的项目里用 make lang（go run ./cmd/app lang extract）提取，
//     在本仓库里可以先生成一个带这个模块的项目，提取后把译文抄回来。
//  3. 运行 go test ./cmd/drugox/... 和 go test -tags e2e ./cmd/drugox/...：端到端测试生成各种项目和模块组合，
//     编译、测试、运行。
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
	// SampleModule 是 drugox module new 的样板模块名。
	SampleModule = "product"
	// MetaDir 是模块目录里放配置片段的目录名，不复制到项目。
	MetaDir = "_templates"
	// MigrationsDir 是迁移目录，每个子目录是一个数据库分组。
	MigrationsDir = "migrations"
	// BusinessGroup 是共享业务库的分组，骨架里模块的迁移都在这里。
	BusinessGroup = "business"
	// TenantGroup 是租户库的分组，多库多租户的模块的迁移生成到这里。
	TenantGroup = "tenant"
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
	// SampleTopic 是样板里只消费的那部分（FeatureConsume）用的 topic，module new --consume 生成时换成参数给的 topic。
	SampleTopic = "shop.product.changed"
)

// 模块的可选功能，名字用在功能标记里，见包文档。
const (
	// FeatureCRUD 是模块的表和增删改查：命令行、biz、data、迁移。只有 --consume 生成的模块没有它。
	FeatureCRUD = "crud"
	// FeatureHTTP 是模块的 HTTP 接口：项目发布的程序有 serve 时打开，没有时 module new 不生成 HTTP 接口。
	FeatureHTTP = "http"
	// FeatureQueue 是 --with-queue：新建记录后发新建事件，模块的消费组处理它。
	FeatureQueue = "queue"
	// FeatureConsume 是 --consume：消费一个 topic，其他功能都不打开，模块只有 entry、service 两层。
	FeatureConsume = "consume"
	// FeatureJob 是 --with-job：清理停用记录的后台任务。
	FeatureJob = "job"
	// FeatureTenantRows 是 --with-tenant-rows：单库多租户，表有 tenant_id 列。
	FeatureTenantRows = "tenant_rows"
	// FeatureTenantDBs 是 --with-tenant-dbs：多库多租户，每个租户一个库。
	FeatureTenantDBs = "tenant_dbs"
)

// Features 是所有可选功能。
var Features = []string{FeatureCRUD, FeatureHTTP, FeatureQueue, FeatureConsume, FeatureJob, FeatureTenantRows, FeatureTenantDBs}

// SourceFeatures 是源码里打开的功能：样板 product 的源码就是带着这些功能的模块。
var SourceFeatures = []string{FeatureCRUD, FeatureHTTP, FeatureQueue, FeatureConsume, FeatureJob, FeatureTenantRows}
