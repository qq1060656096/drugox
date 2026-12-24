// Package templates 内嵌 drugox new 和 drugox module new 使用的 profile 和模块样板。
//
// profiles/ 下每个子目录是一个 profile：一份完整的项目，drugox new --profile <名字> 把它整个复制成新项目。
// empty 是空项目（不写 --profile 时就是它）；hello 是最小的项目，只有 HTTP、配置、日志、多语言和一个不分层的
// hello 模块，没有数据库、缓存和队列；lite、queue、standard、standard-queue、tenant-db 带着图书示例的模块；
// saas 是 SaaS 项目的起点：一个公共库加多个结构一样的业务库，模块是验证码、账号、租户、登录和商品；
// wecom-bot 是企业微信机器人：用长连接收问题，执行本机的 agent CLI 得到回答，只有一个不分层的 bot 模块，
// 没有数据库、缓存和队列，也没有 HTTP 服务。
// drugox 只提供这几种起点，业务怎么做由项目自己决定，所以 profile 之间的不同直接写在各自的目录里：
// 带哪些模块、main.go 里怎么注册、配置里的 topic 和消费组、README 的“示例”一节，tenant-db 还有租户库和
// 按租户选库的 internal/infra/idb，saas 还有业务库和 internal/infra/ 下的 idb（和 tenant-db 的不同）、iauth、icontact、isequence，
// wecom-bot 还有 internal/infra/ 下的 iagent、iwecom 和资料目录 knowledge/。
// 公共的文件每个 profile 各有一份，要一起改，见下面的“修改 profile 或样板”。
//
// module/ 是 drugox module new 的样板，布局和项目一样：internal/module/product 是样板模块（SampleModule），
// migrations/default/ 是它的建表迁移；internal/infra/idbtest 给它的数据层测试连库，只为了让样板在本仓库里
// 能编译、能测试，不复制到项目。
//
// 每个 profile 和 module/ 都是 drugox module 里能编译、能测试的真代码，导入路径前缀是 ProfileImportPath、
// ModuleImportPath。生成时按运行能力（数据库、缓存、队列）和自带命令取舍内容，规则如下，生成器据此工作：
//
//   - 文本文件里的导入路径前缀换成新项目的 module 路径，占位词 AppPlaceholder、LibPlaceholder 换成项目名和库名。
//   - 以 .tmpl 结尾的文件用 text/template 渲染后去掉 .tmpl，字段见 drugox 命令行 cli 包的 projectData：只有项目的
//     名字、运行能力和自带命令，没有 profile 的名字和模块；渲染结果只有空白时不生成这个文件
//     （如不需要服务的项目没有 docker-compose.yml）。
//   - Go 文件开头的 //go:build 只用选数据库的标签 drugox_mysql、drugox_postgres、drugox_sqlserver、drugox_oracle 时，
//     生成器按项目的数据库求值：为假时不复制，为真时复制并去掉这一行。用到别的标签的约束原样保留。
//     都不带这些标签时是 SQLite，SQLite 的文件写成 !drugox_mysql && !drugox_postgres && !drugox_sqlserver && !drugox_oracle。
//     所以在本仓库里要用每个标签再编译、测试一遍。
//   - migrations/<分组>/ 下每个迁移有五种数据库各一份（.sqlite.sql、.mysql.sql、.postgres.sql、.sqlserver.sql、
//     .oracle.sql），生成时只取项目数据库的那份，序号照旧，日期换成当天。模块的迁移在 DefaultGroup，
//     tenant-db 的模块每个租户一个库，在 TenantGroup；saas 的公共库在 DefaultGroup，业务库在 BusinessGroup；
//     QueueGroup 是数据库队列的表，只有用数据库队列的项目要。
//   - drugox module new 只读 module/：复制 internal/module/product 并把 product 的各个词形换成新模块名，
//     迁移接在项目里 DefaultGroup 的后面。模块目录里的 _templates/ 不复制，放要合并进项目配置的片段（模板）：
//     topics.yaml、producers.yaml、consumers.yaml 是 queue 段里 main 连接的 topic、生产者和消费组，
//     先处理功能标记再渲染，把结果插进项目的 config/config.yaml。profile 里的模块没有 _templates/，
//     它们的配置直接写在 profile 的 config/config.yaml.tmpl 里。
//   - hello 和 wecom-bot 没有数据库、缓存和队列：drugox new 不接受 --db、--cache、--queue 和 --commands、--no-commands，
//     它们的模板不按这几项取舍内容，.drugox.yaml 里记 db: none；项目里 module new、migrate new 看到它就拒绝。
//
// # 功能标记
//
// 样板的可选功能（Features）用标记写在 module/ 的源码里，生成时按打开的功能留下或去掉：
// module new 打开 crud，再按 --with-queue、--with-job 打开对应的功能，http 按项目发布的程序有没有 serve
// （cmd/app/main.go 的 BuiltinCommands）打开；--consume 时只打开 consume，topic 是本项目的模块发的新建事件时
// 再打开 uintid。profile 里不用功能标记。
// 标记写在行注释里（Go 是 //，SQL 是 --，TOML、YAML 是 #，注释符号后可以有一个空格），条件的写法同 //go:build：
//
//	//drugox:file queue                    第一行：条件为假时不生成这个文件
//	//drugox:if queue || consume           条件为真时留下到下一个标记之间的行
//	//drugox:elif job
//	//drugox:else
//	//drugox:end
//
// 块可以嵌套。标记行本身都去掉，去掉后多出来的连续空行合并成一行。源码就是打开 SourceFeatures 时生成的样子：
// 这些功能的代码是正常的代码，在本仓库里编译、测试；源码里条件为假的那段（如 drugox:else 后面的）每行用注释符号
// 注释掉，生成时选中它就去掉一层注释符号（外层的段注释掉时，里面的段也只多注释一层）。只有某个功能用到的 import
// 也要放进标记里，否则生成的代码有多余的 import。注释掉的代码只在生成的项目里编译，drugox 命令行的单元测试
// （TestSourceMarkers）检查标记的写法，端到端测试生成各种组合编译、测试。
//
// Go 文件里的 //drugox: 标记不要写在文档注释里，也不要紧挨着文档注释：gofmt 会把紧挨着的 //drugox: 行挪到注释末尾。
// 标记和文档注释之间空一行；注释掉的段里的文档注释写成 // // 开头。包文档必须紧挨着 package，要分两种写时，
// 标记写成 // drugox:if（// 后面有空格），gofmt 把它当成普通的注释文字，不会挪动，见样板的 entry/doc.go。
//
// # 租户
//
// 样板和 tenant-db、saas 以外的 profile 的模块不分租户：Boot 把应用的默认库 a.DB.MustDefault()（配置里的
// database.default.default）交给 data.NewData，仓储收 *gorm.DB，每次读写从 db.WithContext(ctx) 开始，
// 数据层的测试用 internal/infra/idbtest 连库。
//
// tenant-db 的 internal/infra/idb（连同分租户的测试辅助 idb/idbtest）按请求里的租户选库：它的模块是多库多租户，在 data 包里用常量
// Tenancy 声明，通过 idb 用 ctx 里租户的库 tenant_<id>，认不出租户时返回 idb.ErrUnknownTenant，不回退到别的租户的数据。
// 命令的 --tenant-id、配置里的 tenant 段和缓存 bin tenant 只有它有。
//
// saas 的业务库有好几个、结构都一样，一个库里放好几家租户，每张表有 tenant_id；租户在哪个业务库记在公共库的
// tenant.db_name，它自己的 internal/infra/idb 按它选库。租户只从登录后的 token 来，不读请求头，所以没有 tenant 段。
//
// 生成器没有租户参数：module new 在 tenant-db、saas 的项目里生成的模块也不分租户，表在共享业务库（saas 叫公共库）里；
// 要分租户时照项目自己的 idb 包文档手工改：tenant-db 是“把模块改成分租户”一节，saas 是“把模块改成放在业务库里”一节。
//
// # 修改 profile 或样板
//
//  1. 改 profiles/<名字>/ 或 module/ 里的代码。公共的文件（idbtest、Makefile、Dockerfile、同一个模块的代码等）
//     每个 profile 各有一份，改一处时把别处一起改；TestProfilesInSync 检查同一个路径的文件在各处一字不差，
//     漏改的它会指出来。故意要不同的文件写进 profiles_test.go 的 different，只有部分 profile 有的文件写进 only；
//     两份名单的键以 / 结尾时是整个目录。模块的文件组织由 TestModuleLayout 检查，hello 的 hello 模块和
//     wecom-bot 的 bot 模块不分层，是它的例外。
//  2. 运行 go test ./templates/...，再分别加 -tags drugox_mysql、drugox_postgres、drugox_sqlserver、drugox_oracle
//     跑一遍（连数据库的数据层测试要设置 IDB_TEST_<数据库>_DSN，见 idbtest 包）。
//  3. 改了界面文字时更新模块的 translations/zh-CN.toml：生成的项目里用 make lang（go run ./cmd/app lang extract）提取，
//     在本仓库里可以先生成一个带这个模块的项目，提取后把译文抄回来。
//  4. 运行 go test ./cmd/drugox/... 和 go test -tags e2e ./cmd/drugox/...：端到端测试生成各种项目和模块组合，
//     编译、测试、运行。
//
// 加一个 profile：复制最接近的目录，把里面的导入路径前缀换成新目录的，改成要的样子，在 drugox 命令行 cli 包的
// profiles 里加上它（名字、模块、要补上的能力和说明文字），再把它加进 profiles_test.go 的 allProfiles，
// 把和别处不同的文件写进 different。
package templates

// profile 和模块样板的约定，生成器和测试共用。
const (
	// ProfilesDir 是放 profile 的目录，每个子目录是一个 profile。
	ProfilesDir = "profiles"
	// ModuleDir 是放模块样板的目录。
	ModuleDir = "module"
	// ModuleImportPath 是模块样板里 Go 导入路径的前缀，生成时换成项目的 module 路径。
	ModuleImportPath = "github.com/qq1060656096/drugox/templates/" + ModuleDir
	// AppPlaceholder 是 profile 里普通文件中的应用名占位词，生成时换成项目名。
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
	// DefaultGroup 是共享业务库的分组，不分租户的模块的迁移在这里，module new 生成的迁移也加在这里。
	DefaultGroup = "default"
	// TenantGroup 是租户库的分组，profile tenant-db 的模块的迁移在这里。
	TenantGroup = "tenant"
	// BusinessGroup 是业务库的分组，业务库有好几个、结构都一样；profile saas 的 goods 模块的迁移在这里。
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
	// QueueConnection 是 profile 里消息队列连接的名字，模块的 topic、生产者和消费组都在它下面。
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
	// FeatureUintID 和 FeatureConsume 一起用：消息的 ID 是数字（uint64）而不是字符串。--consume 的 topic 是本项目里
	// --with-queue 的模块发的新建事件时打开，两边的类型才一致；别的系统写的消息不打开，ID 按字符串解码。
	FeatureUintID = "uintid"
)

// Features 是所有可选功能。
var Features = []string{FeatureCRUD, FeatureHTTP, FeatureQueue, FeatureConsume, FeatureJob, FeatureUintID}

// SourceFeatures 是源码里打开的功能：样板 product 的源码就是带着这些功能的模块。FeatureUintID 不在里面：
// 源码里只消费的那部分按字符串解码 ID，数字的写法是注释掉的。
var SourceFeatures = []string{FeatureCRUD, FeatureHTTP, FeatureQueue, FeatureConsume, FeatureJob}

// ProfileImportPath 返回 profile name 里 Go 导入路径的前缀，生成时换成新项目的 module 路径。
func ProfileImportPath(name string) string {
	return "github.com/qq1060656096/drugox/templates/" + ProfilesDir + "/" + name
}
