# drugox 开发约定

## profile 和模块样板

### 仓库维护

- `templates/profiles/<名字>/` 是 `drugox new --profile <名字>` 整体复制的独立项目。各自的业务差异直接写在各目录，不加生成器参数或 profile 条件。模板条件只按数据库、缓存、队列和自带命令取舍。命令提示要同时检查项目配置与发布程序启用的命令。
- `templates/module/internal/module/product` 是 `drugox module new` 的样板。改公共文件、分层写法或生成代码时同步更新所有相关 profile、模块样板、测试、项目说明和教程。每个项目的 `AGENTS.md` 必须能独立使用，公共边界和默认写法与本文件一致。
- `templates` 的 `TestProfilesInSync` 要求同一路径的公共文件一致。内容有意不同的列入 `templates/profiles_test.go` 的 `different`，只有部分项目使用的列入 `only`。以 `/` 结尾表示整个目录。`TestModuleLayout` 检查文件组织和模块分层。修改生成规则要验证生成后的项目，包含增量添加资源和裁剪命令的场景。
- drugox 组件包以 `m` 开头（`app` 除外）。项目自己的基础库放在 `internal/infra/`，包名以 `i` 开头，例如 `idbtest`、`idb`、`iauth`、`iagent`。业务模块不带前缀。

### 必须遵守的边界

| 层 | 职责 | 边界 |
| --- | --- | --- |
| `entry` | 解析请求、参数和消息，调用 `service`，把结果和错误映射为协议响应 | 可引用 `biz` 的错误和枚举常量，不直接调用用例或仓储 |
| `service` | 组装 Input 和 Params、编排用例、开启业务事务、转换 Output、处理消息 | 不取 DB，不引用 `data`、GORM 或 HTTP、命令行框架，不重复业务校验 |
| `biz` | 定义业务对象、用例、仓储接口和业务错误，负责整理、校验、默认值和业务规则 | 向仓储透传 `ctx`，不依赖其他层、数据库、缓存或传输协议 |
| `data` | 实现仓储，取当前库，执行 SQL，把私有的 `record` 与业务对象互转 | 不管理事务，不保存请求的句柄，不向其他层或模块传 `*gorm.DB` |

- **事务只由 `service` 开启，只有 `data` 取 DB。** 这条约束针对业务模块。应用入口负责绑定库，`module.go` 的 `Boot` 负责组装，基础库实现选库与事务机制，测试可直接绑定临时库。
- 普通操作传 `ctx`。多次写入必须一起成功、更新后要读回本次结果、跨仓储或模块的同库原子操作，用对应库的 `Transaction`。回调内只向下传 `txCtx`，各仓储用同一角色的 `DB(ctx)` 并检查错误。不能回退到其他库，也不能把事务上下文带出回调。单条独立 SQL 无需另开业务事务。
- 事务失败要返回错误，不能返回未提交的成功结果。用唯一索引保证唯一性。写入失败时用 `mdb.IsDuplicatedKey(db, err)` 识别冲突，映射为业务错误，需要复查时等事务回滚后用外层上下文查（PostgreSQL 的事务撞上后不能再用）。消息和外部调用安排在提交后，需要可靠投递时在事务内写发件箱。
- 模块只操作自己负责的表。跨模块通过公开的业务接口协作，传上下文和业务参数。一个库的事务不能保证另一个库一起回滚。
- 示例和模块样板默认直接读库。需要缓存时由 `data` 维护，事务内直接读库，不往共享缓存写入未提交的数据。更新、删除后在最外层事务成功提交后再清除对应的 key。

### 默认写法

- `service` 方法通常收 `*<方法名>Input`、返回 `*<资源>Output`，只需要一个 ID 时直接收 ID。默认调用一个用例。同一业务规则涉及多个步骤时优先合成一个用例。跨模块协作、分阶段提交、发件箱等可以编排多个用例。
- **先校验再做事**。`biz` 用 `<方法名>Params` 接收输入，需要校验和映射错误字段时加 `validate` 和 `json` 标签，字段名与 Input 一致。内部参数可省略无用标签。多步骤操作在产生副作用前复用 `biz` 的校验方法。消息结构与消息格式校验在 `service`。
- 业务对象按资源命名，不带传输、校验或存储标签。创建有业务规则的对象用 `NewXxx`。简单内部对象、更新用的局部对象和测试数据可直接构造。业务时间由用例确定或由调用方传入，同一操作需要一致的时间时复用 `now`。数据库生成的 ID 和单纯记录写入时间的字段可由仓储填充。
- 分层包的包文档只写在 `doc.go`。`entry` 每种调用方一个文件，如 `http.go`、`cmd.go`、`consumer.go`，多资源可加资源名前缀。`XxxUsecase`、`NewXxxRepo`、`XxxService` 分别放在 `biz`、`data`、`service` 的同名蛇形文件中。仓储共用的辅助函数放在 `data/data.go`。有业务层的模块把消息类型、生产和消费方法放在 `service/event.go`。
- 轻量模块可以只保留 `entry` 和 `service`，消息处理和必要的格式、批次校验可放在对应服务文件。增加持久化或独立的业务规则时再补齐分层。测试与代码同包或相邻，按源文件或测试主题命名。

### 各 profile 的适用范围

- `empty` 是空项目，`lite` 是图书单模块。它们和普通模块都使用应用绑定的 `mdb.Default`。`service` 用 `mdb.Default.Transaction`，`data` 用 `mdb.Default.DB(ctx)`，测试用 `internal/infra/idbtest`。即使项目分租户，`module new` 生成的模块默认也不分租户。
- `standard`、`standard-queue` 和 `tenant-db` 有借阅模块，才有 `book/stock` 及其数据层实现。后两者另有 `notice`。`queue` 的 `bookimport` 没有自己的 `biz`，批次校验在 `service`，图书规则由 `book` 负责。
- `tenant-db` 每个租户一个库，入口通过请求头或 `--tenant-id` 选库，示例未实现用户鉴权。配置段 `tenant` 和缓存 bin `tenant` 仅此项目使用。模块注入 `data.Tenancy`，`service` 用 `s.tenancy.Transaction`，`data` 用 `Tenancy.DB(ctx)`。
- `saas` 有 `verification`、`account`、`tenants`、`oauth`、`roles`、`employees`、`apps`、`goods`。公共库和业务库分别使用 `idb.Public`、`idb.Business` 的 `Transaction` 和 `DB(ctx)`。已登录的 HTTP 请求只信 token 中的租户。注册、登录、平台命令和后台任务按可信流程确定身份。平台全局数据不加租户条件，租户数据即使已经选库也必须按 `tenant_id` 隔离。
- 两种多租户项目各自实现 `internal/infra/idb` 和 `data.Tenancy`，不要求互相同步选库逻辑。具体约定见各自的 `AGENTS.md.tmpl`。
- `wecom-bot` 的 `bot` 只有 `entry`、`service`。`hello` 没有数据库、缓存或队列，只有扁平的 `hello` 模块，例外列在 `flatModules`。

## 语言

注释用中文；代码里的字符串用英文；文档用中文，根目录和 mdb 的 README、教程、成长示例和 SaaS 教程另有可以切换的英文版。

### 用中文

- 代码注释：Go 注释（包括 `doc.go` 包文档和测试文件里的注释），以及配置和构建文件里的注释（`*.yaml`、`*.toml`、`Makefile`、`Dockerfile`、`.env.example`、`.gitignore` 等）。`templates/` 下的 profile 和模块样板也一样。
- 导出的标识符用以名字开头的中文注释，如 `// Config 是……`。一组紧密相关的常量可共用组注释。

### 用英文

- 测试名（`t.Run` 的子测试名）和断言说明。
- 错误信息、日志、命令行输出和帮助文本，包括 Makefile 里 `make help` 显示的 `## 目标: 说明`。错误信息小写开头、不带句号，原样引用的标识符和专名保留大小写。
- 提交信息，沿用 Conventional Commits，如 `feat(mdb): ...`、`docs(mcache): ...`。

### 保持原语言

- 翻译文件 `translations/<语言>.toml`、`testdata/<语言>.toml` 里的译文，如 `zh-CN.toml` 里的中文。
- 测试里专门用来验证多语言、Unicode 的数据，以及示例里翻译后的输出。

### 命令行的界面文字

- `cmd/drugox` 和 `app` 自带的命令显示给用户的文字（帮助、提示、自己的错误信息）用 `mlang.T` 翻译；同一原文需要按语境区分译文时用 `mlang.TC`，需要按数量区分单复数时用 `mlang.FormatPlural`。英文原文（包括单数和复数形式）和 `mlang.TC` 的语境参数都必须是字符串字面量。
- 两边共用的部分在 `internal/clilang`：语言的选择、cobra 帮助文字的翻译、参数个数的检查（用 `clilang.NoArgs`、`clilang.ExactArgs`，不用 `cobra.NoArgs`、`cobra.ExactArgs`）。
- `app` 里用构建命令时传进来的 `lctx` 翻译，不用 `cmd.Context()`：模块的命令里它带的是应用的翻译器，按 `lang.default_language` 翻译。错误信息的英文原文保留 `app: ` 前缀，译文里不带。表格的表头和内容、`queue dead-letter show` 的各项、`config check` 和 `version` 的输出不翻译：脚本会解析它们。
- 改了文字后在改动的包里执行 `go generate`（`./cmd/drugox/internal/cli`、`./app`、`./internal/clilang`），再把这个包 `translations/zh-CN.toml` 里新增的空值填上译文。漏翻或有多余条目时这个包的 `TestTranslationsComplete` 会失败。
- 命令行的语言按 `--lang`（只有 drugox 有）› `DRUGOX_LANG` › `drugox lang set` 保存的默认语言 › 系统语言 › 英语 的顺序决定，见 `cmd/drugox/main.go` 的包文档。`app` 的测试固定用英语（`app/helper_test.go` 的 `init`），要测中文输出时用 `useCLILang`。

### 文档

文档分六类，每件事只在一个地方写全，别处写一句话再链接过去：

| 类别 | 放在哪 | 写什么 |
| --- | --- | --- |
| 教程 | `docs/tutorial/` | 跟着图书示例从安装讲到上线，一章对应一个 profile。第 1～9 章的小节依次是目标、前提、步骤、进一步了解、相关概念；第 10、11 章是下面两行的成长示例和 SaaS 教程，正文在它们自己的目录里，教程的目录和首页的“教程”一节链接过去 |
| 成长示例 | `docs/grow/` | 给第一次来的人看：同一个小项目怎么一步步长成大项目。一步一篇，每篇先说遇到了什么、再说怎么做，后一步接着前一步的代码。内容往简单里收，细节链接到教程；改了里面的命令、代码或输出后，从第 1 步起整个跑一遍 |
| SaaS 教程 | `docs/saas/` | 从安装开始只讲 profile `saas`，读者不用先看别的教程，所以命令、代码和输出都在这里写全，不让读者去照项目的 README 做。每章后一章接着前一章；改了 `saas` 的接口、命令或 `internal/infra/idb` 的用法后同步改，从第 1 章起整个跑一遍 |
| 组件参考 | 各包目录的 `README.md` | 包的用法。小节依次是特点、快速开始、配置、各个用法、驱动、不做的事、错误处理、API 一览、测试；没有内容的小节不写 |
| 运维和原理 | `docs/guides/`（部署、升级、排错）、`docs/architecture.md` | 怎么上线和维护；各部分怎么配合 |
| API 参考 | doc 注释和 `example_test.go` | 在 pkg.go.dev 上看，不另写 |

- 示例的运行步骤只写在 profile 的 `templates/profiles/<名字>/README.md.tmpl` 的“示例”一节里，生成后就是项目的 README。教程让读者照着它做，不抄一遍（`docs/saas/` 例外，见上表）。生成的项目有中英文两份 README，所以 `README.en.md.tmpl` 的“Example”一节同步改。
- 文档用中文。只有根目录的 `README.md`、`mdb/README.md`、`docs/tutorial/`、`docs/grow/` 和 `docs/saas/` 下的文档另有英文版 `<名字>.en.md`，两份内容一一对应，改其中一份时同步改另一份：
  - 标题下的第一行放切换链接：中文版写 `简体中文 | [English](<名字>.en.md)`，英文版写 `[简体中文](<名字>.md) | English`。
  - 英文版里，链接的文档有英文版时，链接到英文版。
- `docs/README.md` 是首页：介绍、安装和全部文档的入口；加了教程的章节或新的包时，在这里加一行。根目录的 `README.md` 和它内容一样，只是链接按根目录写，多一行切换语言和一节许可证；改其中一份时，同步改另一份和 `README.en.md`。
- `go test ./docs/` 检查所有 Markdown 文档：相对链接和锚点都要有效；对有英文版的文档，检查两份都在、切换链接正确、标题层级一一对应、英文版链接到英文版。
