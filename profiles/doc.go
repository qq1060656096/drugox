// Package profiles 内嵌 drugox new 使用的项目模板 profile，
// 用 List 列出、用 Get 取出某个 profile 的描述和文件。
//
// 每个 profile 是本目录下的一个子目录，本身是 drugox module 里能编译、能测试的真实代码，
// 遵守以下约定，drugox 命令据此生成项目，不需要知道具体有哪些 profile：
//
//   - 没有 go.mod，只有 go.mod.tmpl（GoModTemplate）：用 text/template 渲染成新项目的 go.mod，
//     字段 {{.ModulePath}}、{{.DrugoxVersion}}。有 go.mod 的目录会被 go 当成另一个 module，无法嵌入。
//   - Go 导入路径前缀是 github.com/qq1060656096/drugox/profiles/<名字>（Profile.ImportPath），
//     生成时换成新项目的 module 路径。
//   - 应用名写成 drugox-<名字>，库名等不能带连字符的地方写成 drugox_<名字>，生成时分别换成项目名、
//     项目名里的连字符换成下划线。
//   - 以上替换只作用于文本文件：.go、.yaml、.yml、.toml、.md、.sql、Makefile、Dockerfile、
//     .env.example、.gitignore、.dockerignore（.air.toml 也是 .toml），其他文件原样复制。Go 文件替换后再格式化。
//   - runtime/.gitkeep 保留运行目录，数据库、日志等运行时文件仍由 .gitignore 忽略。
//   - profile.yaml（InfoFile）描述 profile，字段见 Profile，不复制到新项目。
//   - 不放 .drugox.yaml：drugox new 在新项目根目录写这个文件，记录 profile 名，drugox module new 按它选样板。
//   - SharedFiles 列出的公共文件在各 profile 之间逐字节相同；个别 profile 必须改的地方（如 queue 的 Dockerfile
//     开 cgo）登记在 SharedFileVariants 里，换回原文后仍然相同。
//   - module_template 写本 profile 的相对目录，或用「profile:相对路径」直接引用另一个 profile 的目录。
//     引用不跟随对方的 module_template，也不把样板带进 drugox new 生成的项目。drugox module new
//     从样板所在的 profile 读取源码和迁移，用它的导入路径前缀做替换；--profile 仍须和项目记录的名字一致。
//   - 样板模块只用三种词形写模块名，例如 Hello、hello、hellos，
//     drugox module new 把它们换成新模块名的对应词形。替换按字符串进行，模块名以外的地方（界面文本、
//     翻译、处理器名）不要出现这些词形，处理器按动作命名，如 handleGet。样板只导入 drugox、第三方包、
//     自己的子包、项目的 migrations 包，以及本 profile 骨架里明确不能删的项目级包（目前只有 saas 的
//     internal/infra/tenantdb，项目的 AGENTS.md 里写明），不导入项目里的其他包，
//     生成的模块才能在同 profile 的任何项目里编译。
//   - 迁移是项目级的，放在 profile 根目录的 migrations/<分组>/ 里，文件名见 mmigrate 包。样板模块的迁移是
//     文件名里的模块等于样板名的那些（如 .article._.sql），drugox module new 把它们改名后复制到项目的
//     migrations/<分组>/，序号接在项目已有的迁移后面，日期换成当天。
//   - 有迁移的 profile 要有 migrations/embed.go（migrations 包，导出 //go:embed */*.sql 的 FS），
//     cmd/app/main.go 把它传给 app.Options 的 Migrations；Makefile 要有 migrate 目标执行 migrate up：
//     drugox module new 生成带迁移的模块后提示执行 make migrate。
//
// 按所需服务和使用场景选择，一共七个 profile：
//
//   - hello：只用到 app、mhttpx、mlang，不需要 MySQL 和 Redis。
//
//   - lite：单机 SQLite 文件，article 提供和 standard 相同的 HTTP 与命令行入口，不使用缓存或消息队列。
//
//   - queue：book 模块演示通过消息队列批量导入图书、按 ISBN 去重和处理死信。业务数据和消息分别存在
//     default 和 queue 分组的 SQLite 文件里。消费者和 topic 要在配置里一一声明，不能随新模块一起复制，
//     因此样板用 lite:internal/module/article，项目本身只注册 book。
//
//   - standard：单库 MySQL + Redis，带缓存和增删改查示例模块 article，不带消息队列。表结构写在项目根目录
//     migrations/ 的迁移文件里，由应用的 migrate up 命令执行，docker compose 的 migrate 服务在应用启动前执行它。
//
//   - plus：standard 加上消息队列，配了两个连接：kafka（Kafka）和 mysql（database 驱动，消息存在 default 库里），
//     各有一个示例模块：webhook 走 Kafka，mail 走 MySQL。样板模块仍是不用队列的 article，原因同 queue。
//     docker compose 多了 kafka 和 consumer 服务，migrate 服务在迁移后执行 queue topic create --all。
//
//   - saas：plus 加上多租户，每个租户一个库。default 分组是平台库（队列的表也在这里），business 分组是租户库，
//     按请求头 x-tenant-id 识别租户（required）。租户 ID 到库名的映射和切库在 internal/infra/tenantdb，
//     样板 article 的数据存在租户库里（迁移在 migrations/business/），缓存用 scope: tenant 的 bin，命令行用 --tenant
//     指定租户；队列消息自动带着租户。docker compose 的 mysql 第一次启动时建两个示例租户库。
//
//   - rag：本地文档检索与带出处的问答，用 PostgreSQL、pgvector 和 Ollama；新模块样板仍是 hello。
//
// # 新增 profile
//
//  1. 新建目录 profiles/<名字>/，照 hello、lite、queue、standard、plus、saas 或 rag 写代码，遵守上面的约定；公共文件从已有 profile 复制。
//  2. 写 profile.yaml：name（等于目录名）、description、module_template、notes。
//  3. 运行 go generate ./cmd/drugox/internal/cli，在 cmd/drugox/internal/cli/translations/zh-CN.toml 填写说明的中文译文。
//  4. 运行 go test ./profiles/ ./cmd/drugox/... 和 go test -tags e2e ./cmd/drugox/...。
//
// 不需要改 drugox 命令和本包的代码：FS 用 //go:embed all:* 嵌入本目录的所有内容，新目录自动嵌入；
// List 自动发现含 profile.yaml 的子目录，端到端测试会覆盖每个 profile。
package profiles
