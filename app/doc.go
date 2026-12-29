// Package app 是 drugox 的应用内核：按配置按需创建组件（日志、翻译、数据库、Redis、缓存、消息队列），
// 装配路由和中间件，按顺序启动、关闭模块，并提供命令行（serve、lang extract、config check、module list、route list、
// job list、job run、migrate status、migrate up、queue status、queue topic list、queue topic create、queue consumer list、queue consumer create、
// queue consumer lag、queue consumer run、queue dead-letter list、queue dead-letter show、queue dead-letter replay、queue dead-letter skip、version）。
//
// 项目的 main.go 只调用 Main，模块显式传入，不做自动发现；项目的数据库迁移用 Migrations 传入：
//
//	func main() {
//		app.Main(app.Options{
//			Modules:    []app.Module{article.Module(), user.Module()},
//			Migrations: migrations.FS,
//		})
//	}
//
// # 模块
//
// 模块用一个 Module 结构体声明自己，除 Name 外都可选：
//
//	//go:embed translations
//	var files embed.FS
//
//	func Module() app.Module {
//		translations, _ := fs.Sub(files, "translations")
//		var h *handler
//		return app.Module{
//			Name:         "article",
//			Translations: translations,
//			Boot: func(ctx context.Context, a *app.App) error {
//				h = newHandler(a.DB.MustDefault().DB(), a.Cache.MustBin("default"))
//				return nil
//			},
//			Routes: func(r chi.Router, a *app.App) {
//				r.Get("/articles/{id}", mhttpx.Handle(h.get))
//			},
//		}
//	}
//
// 各字段的用法：
//
//	Name          模块名：小写字母开头，只包含小写字母、数字、下划线，最长 64 个字符，不能和核心配置段重名。
//	              同时是建议的日志通道名（a.Log.Channel(Name)）和模块配置段名（a.Config.Decode(Name, &cfg)）。
//	Requires      依赖的模块名。New 时检查它们都已注册并排在本模块前面，否则返回 ErrUnmetRequirement；
//	              只检查，不会自动加入模块或调整顺序。只写直接依赖的模块。
//	Translations  translations 目录，根目录下直接是 <语言>.toml，见 mlang 包。
//	Boot          启动时组装服务：取 a.DB、a.Redis、a.Cache、a.Log 等，返回错误时启动失败。
//	CheckConfig   检查本模块的配置段。config check 不启动应用，靠它查出 Boot 时才会报的配置问题；
//	              这时只能用 a.Name、a.Env、a.Config、a.Modules。
//	Routes        所有模块 Boot 之后注册路由。r 是这个模块独立的路由分组，
//	              在 r 上 Use 的中间件只作用于本模块。
//	Shutdown      关闭时释放 Boot 里申请的资源，按注册顺序的倒序调用，只调用 Boot 成功的模块。
//	Commands      模块自己的子命令，挂到根命令下。帮助文字用传进来的 lctx 翻译，和自带命令的帮助同一种语言。
//	              构造命令时 a 还没有初始化，只能在 Run/RunE 里使用；
//	              执行时 a 已经 New 并 Boot（不启动 HTTP），cmd.Context() 里带着 a.Lang，命令结束后 Shutdown。
//	Jobs          模块的任务（mjob.Job），跑完就结束，由系统定时任务调用 job run <模块名>:<任务名> 执行。
//	              任务名不用带模块名，在本模块里不重复即可。和 Commands 一样，构造时 a 还没有初始化，
//	              只能在任务的 Run 里使用 a。
//	Consumers     模块的消息队列消费者（Consumer）：连接名、消费组 ID 和处理函数，
//	              如 {Connection: "main", GroupID: "<group_id>", Handler: 处理函数}。
//	              订阅哪些 topic、失败了怎么办都写在配置的 queue 段里；配置里的消费组和返回的要一一对应，
//	              多一个、少一个、重复一个 New 都返回错误。消费者由 queue consumer run 在常驻进程里运行，serve 不运行。
//	              和 Commands 一样，New 创建队列后调用，这时组件已经创建、还没有 Boot；处理函数执行时 a 已经 Boot。
//	              有模块设置了 Consumers 时必须配 queue 段。
//
// 模块不带数据库迁移。迁移是项目级的，见「数据库迁移」。
//
// # 数据库迁移
//
// 项目的迁移放在一个迁移目录里（drugox new 生成的项目是根目录的 migrations/，由 migrations 包 embed），
// 用 Options.Migrations 传入。每个子目录是 database 配置里的一个分组，每个分组一条序号线，各模块的迁移按建的先后
// 排在同一条线上；文件名是 <序号>_<日期>_<名字>.<模块>.<驱动>.sql，模块只是标签，所有数据库通用的文件驱动写 _。
// 规则见 mmigrate 包，新文件用 drugox migrate new <模块> <名字> 生成。迁移由 migrate up 执行，应用启动时不执行。
//
// # 生命周期
//
//	New        读取配置 → 检查顶层段名 → 解码并一次校验所有段 → 创建 mlog（不改 slog 的默认 logger）
//	           → 创建 mlang，依次加载 mhttpx、mvalid、app、各模块、项目 translations/ 的翻译（后加载的覆盖先加载的）
//	           → 按需创建 mdb、mredis、mcache → 按需创建 mqueue，调用模块的 Consumers 注册消费者并对照配置
//	           （migrate 和 queue 里不 Boot 的命令不对照，处理函数没写好时也能用）→ 装配路由。
//	           中途失败时关闭已经创建的组件。
//	Boot       Ping 数据库和 Redis → 按注册顺序调用模块 Boot → 按注册顺序调用模块 Routes。
//	Run        在 http.addr 上启动 HTTP 服务，阻塞到 ctx 取消（返回 nil）或服务出错。
//	Shutdown   优雅关闭 HTTP 服务 → 倒序调用模块 Shutdown → 关闭 queue → cache → redis → database → log。
//
// 中间件顺序：Options.Middlewares → RequestID → 语言协商 → AccessLog → Recoverer → ErrorLog → Timeout（http.request_timeout > 0 时）
// → 租户（配了 tenant 段时，只作用于模块的路由）。404、405 和租户识别失败（400）都返回 RFC 9457 的 problem JSON。
// /healthz 只要进程活着就返回 200；/readyz 检查数据库和 Redis 的 Ping，失败返回 503。
// 两个健康检查地址不经过租户中间件，不要对公网开放。
//
// # 配置
//
// 顶层段只能是下面的核心段和模块名，其他段名报错（防止拼错）。除 app 外都可选，
// 没配的组件不创建（对应字段为 nil）；没有任何值的段（如 tenant: {}）视为没配：
//
//	app:                          # 必填
//	  name: myshop                # 必填
//	  env: dev                    # dev / test / prod，默认 prod
//	http:                         # 不配时都用默认值
//	  addr: ":8080"
//	  read_header_timeout: 10s
//	  read_timeout: 30s
//	  write_timeout: 30s
//	  idle_timeout: 120s
//	  shutdown_timeout: 30s       # 优雅关闭最多等待的时间，必须大于 0
//	  request_timeout: 0s         # 大于 0 时给每个请求的 ctx 设置截止时间
//	log: { ... }                  # mlog.Config；不配输出时打到控制台
//	lang: { ... }                 # mlang.Config；不配时源语言和默认语言都是 en
//	tenant: { ... }               # mtenant.Config；配了才挂租户中间件
//	database: { ... }             # mdb.Config
//	redis: { ... }                # mredis.Config
//	cache: { ... }                # mcache.Config；用到 redis 驱动时必须配 redis
//	queue: { ... }                # mqueue.Config（连接的列表）；有模块设置了 Consumers 时必须配
//	article: { ... }              # 模块自己的配置段，段名是模块名，由模块自己解码
//
// 项目级翻译目录 translations/ 和配置文件、.env 一样按当前目录（项目根目录）查找。
//
// # 命令行
//
// 全局 flag：--config（默认 Options.ConfigFile，为空时是 config/config.yaml）、
// --env-file（默认 Options.EnvFile，为空时是 .env；文件不存在时忽略）。
//
//	serve                                     New → Boot → Run，收到 SIGINT、SIGTERM 后用 http.shutdown_timeout 调用 Shutdown
//	lang extract   [--src .] [--module-root internal/module] [--lang ...] [--prune] [--dry-run]
//	                                          提取待翻译文本写进 <module-root>/<模块>/translations/<语言>.toml，
//	                                          模块外的写进 translations/<语言>.toml；--lang 默认是配置里除源语言外的所有语言。
//	                                          --dry-run 不写文件，只打印每个文件会新建、更新还是不变，以及新增和不再使用的条目
//	config check                              加载并校验配置，打印生效的配置（敏感值打码），失败返回非零
//	module list                               按注册顺序列出模块（名字、Requires、提供的部分、命令），
//	                                          再检查模块名和 Requires，有问题时返回非零；不读配置
//	route list                                New → Boot 后用 chi.Walk 按路径列出所有路由（方法、完整路径、模块），
//	                                          匹配所有方法的路由合并成一行 *
//	job list                                  按模块注册顺序列出所有任务（<模块名>:<任务名>、说明）；不读配置
//	job run <模块名>:<任务名>                 New → Boot 后执行一次任务，结束后 Shutdown；任务失败时返回非零，
//	                                          收到 SIGINT、SIGTERM 时取消任务的 ctx
//	migrate status [--group] [--conn] [--database]
//	                                          列出每个目标库执行到的序号、最大序号和待执行的序号
//	migrate up     [--group] [--conn] [--database] [--dry-run]
//	                                          按顺序执行还没执行的迁移，出错就停；不加锁，只从一个地方执行。
//	                                          --dry-run 什么都不执行，只按顺序打印每个目标库上要执行的文件
//	queue topic list [topic...] [--connection]
//	                                          列出声明的 topic（默认所有）：配置的分区数、保留时间，后端里实际的，以及状态
//	                                          （ok、missing、partitions_mismatch、retention_mismatch）；只有缺 topic 时返回非零
//	queue topic create (--all | topic...) [--connection] [--partitions] [--retention] [--save-config] [--dry-run]
//	                                          按配置建出给了名字的 topic，--all 建出所有声明了的，两者必须写一个；已有的不动，
//	                                          可以重复执行。没有声明的名字按 --partitions、--retention 建，--save-config
//	                                          再把它加进配置文件。--dry-run 什么都不改，只打印数据库连接上要执行的 SQL
//	queue status [group_id...] [--connection]
//	                                          一个消费组（默认所有）一行，列出各分区加在一起的积压、待处理的死信条数和最早一条的时间
//	queue consumer list [group_id...] [--connection]
//	                                          列出消费组（group_id、连接、订阅的 topic、次数用完后怎么办、死信 topic、死信消费组）；不读后端
//	queue consumer create (--all | group_id...) [--connection] [--topic] [--auto-offset-reset] [--save-config] [--dry-run]
//	                                          给消费组和它的死信消费组在每个分区上定下起始位置，已经有位置的不动，可以重复执行；
//	                                          配置里没有的按 --topic、--auto-offset-reset 建，--save-config 再把它加进配置文件，之后要在代码里
//	                                          注册处理函数，应用才能启动。--dry-run 同上
//	queue consumer lag [group_id...] [--connection]
//	                                          列出消费组（默认所有）在各分区上已提交的位置和积压
//	queue consumer run (--all | group_id...) [--connection]
//	                                          New → Boot 后运行给了 group_id 的消费组的消费者，--all 运行所有，两者必须写一个；
//	                                          先检查用到的 topic 都存在；收到 SIGINT、SIGTERM 后处理完正在处理的消息再 Shutdown
//	queue dead-letter list [group_id...] [--connection]
//	                                          列出有死信的消费组（默认所有）在死信 topic 各分区上待处理的条数和最早一条的时间
//	queue dead-letter show <group_id> [--connection] [--partition] [--limit] [--offset]
//	                                          查看待处理的死信（默认最早的 10 条），或者按分区、位置查看一条
//	queue dead-letter replay <group_id> (--all | --limit n) [--connection] [--partition] [--dry-run]
//	                                          New → Boot 后把待处理的死信一条一条交给消费组的处理函数，成功一条游标移过一条，
//	                                          失败就停在那条上；不往任何 topic 写。--dry-run 照样 Boot，只打印选中的死信，
//	                                          不调用处理函数，也不移动游标
//	queue dead-letter skip <group_id> (--all | --limit n) [--connection] [--partition] [--dry-run]
//	                                          不处理，只把游标移过待处理的死信。--dry-run 只打印选中的死信
//	version                                   打印应用（主模块）、drugox 和 Go 的版本
//
// lang extract、config check、module list、job list 不创建组件，也不启动 HTTP。route list、job run 和模块的
// Commands 一样先 New 并 Boot（不启动 HTTP），结束后 Shutdown；queue consumer run、queue dead-letter replay 也是这样。
// migrate status、migrate up 和 queue 的其他子命令只 New 不 Boot（模块的 Boot 可能要用到迁移建的表），结束后 Shutdown。模块的 Commands 返回的命令也挂到根命令下。
//
// 这些自带命令和 completion 默认都挂上。只有命令的应用用 Options.BuiltinCommands 只挂需要的，按顶层命令名写，
// 如 []string{"version"}，空切片一个都不挂；没挂的命令不在帮助里，也不能执行。编译时带上 drugox_app_all_commands 标签时
// 不管 BuiltinCommands，全部挂上，给开发、运维用（执行 migrate up 等）。模块的命令总是挂上，但不能用任何自带命令的名字
// （没挂的也不行），这样两种编译出来的模块命令一样；只有 completion 可以由模块自己提供。
//
// 自带命令的帮助、提示和命令自己的错误信息有英语和简体中文两种，语言和 drugox 命令行用同一套设置，取第一个设置了的：
// DRUGOX_LANG 环境变量、drugox lang set 保存的默认语言、系统语言、英语；没有 --lang 参数。
// 表格、config check 和 version 的输出、示例命令、组件返回的错误和日志不翻译，脚本里要固定用英语时设 DRUGOX_LANG=en。
// 模块命令里的 mlang.T(cmd.Context(), ...) 不受它影响，按 lang.default_language 翻译。
package app
