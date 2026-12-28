# drugox 开发约定

## profile 和模块样板

- `templates/profiles/<名字>/` 每个目录是一个 profile：一份完整的项目，`drugox new --profile <名字>` 整个复制。drugox 只提供这几种起点，业务怎么做由项目自己决定，所以 profile 之间的不同直接写在各自的目录里，不写成模板条件（模板里只有数据库、缓存、队列和自带命令的条件），也不加生成器参数。
- 公共的文件每个 profile 各有一份（`internal/infra/idbtest`、`Makefile.tmpl`、同一个模块的代码等），改一处时所有 profile 一起改，`templates/module/` 里有的也一起改。`templates` 包的 `TestProfilesInSync` 检查同一个路径的文件在各处一字不差；故意要不同的文件写进 `templates/profiles_test.go` 的 `different`，只有部分 profile 有的文件写进 `only`，两份名单的键以 `/` 结尾时是整个目录。
- 多租户只在 `tenant-db` 和 `saas` 里，两个是不同的做法。它们都有按租户选库的 `internal/infra/idb` 和模块 `data` 包的 `Tenancy`，包名一样，代码各写各的，改一份时不用跟着改另一份：
  - `tenant-db`：每个租户一个库，租户由请求头或 `--tenant-id` 指定。命令的 `--tenant-id`、配置的 `tenant` 段和缓存 bin `tenant` 只有它有。
  - `saas`：一个公共库加几个结构一样的业务库，一个业务库放好几家租户，表里用 `tenant_id` 分开。租户只从登录后的 token 来。`idb.Public` 复用应用入口绑定的 `mdb.Default`，读写业务库的路由在登录后挂 `idb.BusinessMiddleware`。普通操作直接传 `ctx`，`service` 用对应库的 `Transaction` 并向下传回调的子上下文，仓储用 `DB(ctx)` 取当前句柄。原生 GORM 事务通过 `WithDB(ctx, tx)` 显式绑定。它不是图书示例，模块是 `verification`、`account`、`tenants`、`oauth`、`roles`、`employees`、`apps`、`goods`。
- 别的 profile 和模块样板的模块不分租户，`product` 和别的 profile 里的图书模块不受上面两种做法影响；`module new` 在 `tenant-db`、`saas` 的项目里生成的模块也不分租户。不分租户的模块由 `app` 在入口绑定默认库，仓储用 `mdb.Default.DB(ctx)`，`service` 用 `mdb.Default.Transaction` 开启事务，测试用 `internal/infra/idbtest` 连库。`hello` 没有数据库、缓存和队列，公共文件里它自己写死的那几份（`Makefile.tmpl`、`go.mod.tmpl` 等）也列在 `different` 里。
- 所有模块的业务事务都由 `service` 开启。`biz` 原样传递上下文，`data` 只调用对应库的 `DB(ctx)` 取当前句柄。普通操作传原上下文，事务内传回调的子上下文。`tenant-db` 由 `module.go` 把 `data.Tenancy` 传给服务构造函数，服务用 `s.tenancy.Transaction` 开启事务。
- `templates/module/` 是 `drugox module new` 的样板，样板模块是 `internal/module/product`。
- 模块样板和示例模块都直接读库，不用缓存。缓存是模块 `data` 包自己的事：要缓存时仓储自己读、自己在修改和删除后删 key，别的层和别的模块不知道有缓存，给别的模块用的包（如 `book/stock`）不带缓存的函数。`book/stock` 是给借阅模块用的，没有借阅模块的 `lite`、`queue` 不带它。项目的 `cache` 配置、`--cache` 和 `idbtest.Cache` 留给要缓存的模块用。
- profile 里的图书示例模块（book、bookimport、lending、notice）和模块样板 product 用同样的文件组织，`templates` 包的 `TestModuleLayout` 检查这一点（`wecom-bot` 的 bot 也一样；`hello` 的 hello 模块只有一个处理器，不分 `entry`、`service`、`biz`、`data`，是测试里 `flatModules` 列出的例外）：
  - `entry`、`service`、`biz`、`data` 每个包的包文档只写在 `doc.go`。
  - `entry` 每种调用方一个文件：`http.go`、`cmd.go`、`consumer.go`，多个资源时如 `<资源>_http.go`。
  - `biz`、`data`、`service` 按名字分文件：`XxxUsecase`、`XxxRepo`（`NewXxxRepo`）、`XxxService` 放在 `xxx.go`（蛇形，如 `order_item.go`）；`data/data.go` 放各仓储共用的辅助函数，`tenant-db` 的模块还放 `Tenancy`。在 `saas` 中，这个文件放 `Tenancy` 和共用的租户过滤方法。`service/event.go` 放发消息、处理消息的选项和方法。
- 示例模块和模块样板三层的类型也按同一个约定写，照下表；校验、整理、默认值都在 `biz`，`service` 负责开启事务、把 Input 拼成 Params 调用 usecase、把结果转成 Output、提交后发消息（消息的类型和对消息的校验留在 `service`）。`service` 的一个方法只调一个 usecase 方法；要做几件事时怎么办，见 `templates/profiles/empty/AGENTS.md.tmpl` 的“先校验再做事”：

  | 层 | 方法收 | 方法返回 | 类型怎么叫 |
  | --- | --- | --- | --- |
  | `service` | Input | Output | `<方法名>Input`、`<资源>Output`；只要一个 ID 的方法直接收 id，不建 Input |
  | `biz` | Params | 业务对象 | `<方法名>Params`（带 `validate` 和 `json` 标签）、`<资源>`（如 `Book`，不加后缀、不带标签），新的业务对象用工厂 `New<资源>` 造 |
  | `data` | 业务对象 | 业务对象 | 表的一行是私有的 `record`，只在 `data` 里用 |

  `bookimport` 没有自己的 `biz`，批次大小的校验留在它的 `service` 里；`bot` 没有自己的表，也只有 `entry` 和 `service`。
- 改样板的文件组织或写法时，示例模块一起改；新加示例模块照样板写。
- 包名的前缀：drugox 的组件包以 `m` 开头（`app` 除外）；生成的项目里，自己的基础库放在 `internal/infra/`，包名以 `i` 开头（i 表示 infra，如 `idbtest`，`tenant-db`、`saas` 还有 `idb`，`saas` 另有 `iauth`、`icontact`、`isequence`，`wecom-bot` 有 `iagent`、`iwecom`）；业务模块不带前缀。

## 语言

注释用中文；代码里的字符串用英文；文档用中文，根目录和 mdb 的 README、教程、成长示例和 SaaS 教程另有可以切换的英文版。

### 用中文

- 代码注释：Go 注释（包括 `doc.go` 包文档和测试文件里的注释），以及配置和构建文件里的注释（`*.yaml`、`*.toml`、`Makefile`、`Dockerfile`、`.env.example`、`.gitignore` 等）。`templates/` 下的 profile 和模块样板也一样。
- 导出的标识符都要有以名字开头的注释，如 `// Config 是……`。

### 用英文

- 测试名（`t.Run` 的子测试名）和断言说明。
- 错误信息、日志、命令行输出和帮助文本，包括 Makefile 里 `make help` 显示的 `## 目标: 说明`。错误信息小写开头、不带句号。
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
