# templates

`templates` 内嵌 `drugox new` 用的 profile 和 `drugox module new`、`drugox module resource add`、`drugox module consumer add` 用的模块样板。改生成出来的项目、图书示例或 `product` 样板时改这里。

## profile

`profiles/` 下每个子目录是一个 profile：一份完整的项目，`drugox new --profile <名字>` 把它整个复制成新项目。drugox 只提供这几种起点，业务怎么做由项目自己决定，所以 profile 之间的不同直接写在各自的目录里，打开目录就能看到生成出来是什么。

| profile | 目录 | 模块（按注册顺序） | 和别的 profile 不同的地方 |
| --- | --- | --- | --- |
| `empty` | [profiles/empty](profiles/empty/README.md.tmpl) | 无 | 空项目，不写 `--profile` 时就是它；只有它能配 `--commands`、`--no-commands` |
| `hello` | [profiles/hello](profiles/hello/README.md.tmpl) | [`hello`](profiles/hello/internal/module/hello/module.go) | 最小的项目：只有 HTTP、配置、日志、多语言，没有数据库、缓存、队列和迁移，不接受 `--db`、`--cache`、`--queue`；`go.mod` 里没有 drugox 的 `tool` 指令，项目里不能 `module new`、`migrate new`；模块不分层 |
| `lite` | [profiles/lite](profiles/lite/README.md.tmpl) | [`book`](profiles/lite/internal/module/book/module.go) | |
| `queue` | [profiles/queue](profiles/queue/README.md.tmpl) | [`book`](profiles/queue/internal/module/book/module.go)、[`bookimport`](profiles/queue/internal/module/bookimport/module.go) | 配置里有 `book.import` 的 topic、生产者和消费组 |
| `standard` | [profiles/standard](profiles/standard/README.md.tmpl) | [`book`](profiles/standard/internal/module/book/module.go)、[`lending`](profiles/standard/internal/module/lending/module.go) | 配置里有 `lending` 段 |
| `standard-queue` | [profiles/standard-queue](profiles/standard-queue/README.md.tmpl) | [`book`](profiles/standard-queue/internal/module/book/module.go)、[`lending`](profiles/standard-queue/internal/module/lending/module.go)、[`notice`](profiles/standard-queue/internal/module/notice/module.go) | 配置里有 `notice` 的 topic、生产者、消费组和 `lending`、`notice` 段 |
| `tenant-db` | [profiles/tenant-db](profiles/tenant-db/README.md.tmpl) | 同 `standard-queue` | 多租户，每个租户一个库：按请求里的租户 ID 选库的 `internal/infra/idb`。三个模块都这样分（`Tenancy` 是 `idb.TenantDBs`），迁移在 `migrations/tenant/`，命令有 `--tenant-id`，配置里有 `database.tenant`、`tenant` 段和缓存 bin `tenant`，开发环境有建租户库的脚本 |
| `saas` | [profiles/saas](profiles/saas/README.md.tmpl) | [`verification`](profiles/saas/internal/module/verification/module.go)、[`account`](profiles/saas/internal/module/account/module.go)、[`tenants`](profiles/saas/internal/module/tenants/module.go)、[`oauth`](profiles/saas/internal/module/oauth/module.go)、[`roles`](profiles/saas/internal/module/roles/module.go)、[`employees`](profiles/saas/internal/module/employees/module.go)、[`apps`](profiles/saas/internal/module/apps/module.go)、[`goods`](profiles/saas/internal/module/goods/module.go) | SaaS 项目的起点，不是图书示例。多租户，一个公共库加几个结构一样的业务库，一个业务库放好几家租户，表里用 `tenant_id` 分开；`internal/infra/idb` 和 `tenant-db` 的同名、写法不同，查租户表的 `db_name` 选库。另有 `iauth`（密码和 token）、`icontact`（整理手机号）、`isequence`（发号）。租户只从登录后的 token 来，没有 `tenant` 段和 `--tenant-id`；业务库的迁移在 `migrations/business/`，配置里有 `database.business` 和 `verification`、`tenants`、`oauth` 段，开发环境有建业务库的脚本；环境变量 `OAUTH_SIGNING_SECRET` 必填 |
| `wecom-bot` | [profiles/wecom-bot](profiles/wecom-bot/README.md.tmpl) | [`bot`](profiles/wecom-bot/internal/module/bot/module.go) | 企业微信机器人，不是图书示例：`bot run` 用长连接收问题、发到队列，消费者执行本机的 agent CLI，把回答发回去。模块没有 HTTP 接口，也没有自己的表，只有 `entry` 和 `service`；配置里有 `bot.question` 的 topic、生产者、消费组和 `bot` 段，日志写到标准错误。基础库有 `iagent`（执行 agent CLI）和 `iwecom`（企业微信的客户端），`knowledge/` 是给 CLI 看的示例资料；环境变量 `WECOM_BOT_ID`、`WECOM_BOT_SECRET` 只有 `bot run` 要用 |

除了 `tenant-db`、`saas`，各个 profile 的模块和 `module/` 的样板都不分租户（`hello` 没有数据库，下面说的都没有；`wecom-bot` 的模块没有表）：`app` 在入口绑定默认库（`database.default.default`），仓储用 `mdb.Default.DB(ctx)` 取当前句柄，迁移在 `migrations/default/`，数据层的测试用 `internal/infra/idbtest` 连库。

每个 profile 的运行步骤写在它的 `README.md.tmpl`、`README.en.md.tmpl` 的“示例”一节，生成后就是项目的 README。
profile 的名字、带哪些模块、要补上的运行能力，命令行还记了一份，在 [profile.go](../cmd/drugox/internal/cli/profile.go)，给 `drugox profile list` 和参数检查用。

### 公共文件一起改

公共的文件每个 profile 各有一份：`internal/infra/idbtest`、`Makefile.tmpl`、`Dockerfile.tmpl`、`docs/agent/`，以及同一个模块在几个 profile 里的代码（如 `book` 有五份）。改一处时把别处一起改。`TestProfilesInSync` 检查：

- 同一个路径的文件在各个 profile 和 `module/` 里一字不差（导入路径里的目录名除外；迁移文件不看分组和序号）；
- 模块和迁移以外的文件每个 profile 都有，同一个模块在各个 profile 里文件一样多。

故意要不同的文件写进 [profiles_test.go](profiles_test.go) 的 `different`（路径 → 和别处不同的 profile），只有部分 profile 有的文件写进 `only`（路径 → 有它的 profile，模块样板也有时加上 `ModuleDir`）。名单里过时的条目测试也会指出来。

两份名单的键都可以是以 `/` 结尾的目录：

- `different` 里的目录条目：列出的 profile 里这个目录整个不对照，目录下的文件内容可以不同，也可以比别处多或者少。只给整个另写的目录用，现在只有 `"internal/infra/idb/": {"saas"}` 一条：两个 profile 的 `idb` 同名，选库的办法不同，各写各的。整个目录放宽后，目录下本该一样的文件也不再对照，所以 `tenant-db` 的模块是按文件列的（如 `"internal/module/book/data/data.go": {"tenant-db"}`）。
- `only` 里的目录条目，如 `"internal/infra/idb/": {"tenant-db", "saas"}`、`"docker/": except("hello")`：目录下的所有文件都只有列出的 profile 有，而且它们每个都有。
- 一个文件同时有几条管着时只看最具体的一条：先找文件自己的条目，再从里到外找包含它的目录条目，几条之间不合并。如 `docker/` 除了 `hello` 都有，其中 `docker/mysql/01-tenants.sql.tmpl` 另有一条，只有 `tenant-db` 有。

`hello` 没有数据库、缓存和队列，名单里它的条目最多：`Makefile.tmpl`、`go.mod.tmpl`、`Dockerfile.tmpl`、`AGENTS.md.tmpl` 等是写死的一份，驱动文件、`docker/`、`docs/agent/`、`internal/infra/idbtest/`、`migrations/` 都没有。给别的 profile 改这些公共文件时，看一下它的那份要不要跟着改。

### 加一个 profile

1. 复制最接近的目录，把里面的导入路径前缀 `github.com/qq1060656096/drugox/templates/profiles/<旧名字>` 换成新目录的。
2. 改成要的样子：模块、`cmd/app/main.go` 里的注册、`config/config.yaml.tmpl`、两份 README。
3. 在 `profile.go` 的 `profiles` 里加上它，写上说明文字并翻译（见仓库 `AGENTS.md` 的“命令行的界面文字”）。
4. 把和别处不同的文件写进 `different`，把它加进 `profiles_test.go` 的 `allProfiles`。

## 模块样板

`module/` 是 `drugox module new` 的样板，`drugox module resource add`、`drugox module consumer add` 给已有的模块加代码时用的也是它，布局和项目一样：

| 路径 | 内容 |
| --- | --- |
| `module/internal/module/product/` | 样板模块，生成时把 `product` 的各个词形改成新模块名的（`Product` → `OrderItem`、`productRepo` → `orderItemRepo`、`products` → `order_items`）。各层照 Kratos 命名：`NewProductRepo`，`biz.ProductUsecase`，`service.ProductService`。各层的类型：`service` 的 `CreateProduct` 收 `*CreateProductInput`、返回 `*ProductOutput`；`biz` 的 `CreateProduct` 收 `CreateProductParams`、返回业务对象 `*Product`，校验和默认值在 `biz`；`data` 收发 `biz.Product`，表的行 `record` 只在 `data` 里。需要事务时由 `service` 开启，`biz` 传递上下文，`data` 调用 `DB(ctx)` 取库 |
| `module/internal/module/product/_templates/` | 不复制，里面是要合并进项目 `config/config.yaml` 的片段：队列的 topic、生产者、消费组。`module new` 带 `--with-queue`、`--consume` 和 `module consumer add` 时把它们插进已有项目的配置 |
| `module/migrations/default/` | 样板的建表迁移，SQLite、MySQL、PostgreSQL、SQL Server、Oracle 各一份，生成时接在项目里 `default` 分组的后面 |
| `module/internal/infra/idbtest/` | 给样板的数据层测试建临时库、执行迁移，和 profile 里的是同一份；只为了让样板在本仓库里能编译、能测试，不复制到项目（项目里已经有自己的一份） |

## 生成规则

- 每个 profile 和 `module/` 都是本仓库里能编译、能测试的真代码，导入路径前缀是 `github.com/qq1060656096/drugox/templates/profiles/<名字>` 和 `github.com/qq1060656096/drugox/templates/module`，生成时换成项目的 module 路径。
- 以 `.tmpl` 结尾的文件用 `text/template` 渲染后去掉 `.tmpl`；渲染结果只有空白时不生成。模板里只有项目的名字、运行能力（`--db`、`--cache`、`--queue`）和自带命令（`--commands`）这几种条件，没有 profile 的条件：`TestProfilesHaveNoBusinessConditions` 检查这一点。
- Go 文件开头的 `//go:build` 只用选数据库的标签 `drugox_mysql`、`drugox_postgres`、`drugox_sqlserver`、`drugox_oracle` 时，生成器按项目的数据库求值：为假时不复制，为真时复制并去掉这一行。都不带这些标签时是 SQLite，所以 SQLite 的文件写成 `!drugox_mysql && !drugox_postgres && !drugox_sqlserver && !drugox_oracle`。
- 迁移每种数据库一份，生成时只取项目数据库的那份，序号照旧，日期换成当天；模块的迁移在 `migrations/default/`（`tenant-db` 的在 `migrations/tenant/`，`saas` 的 `goods` 在 `migrations/business/`），`migrations/queue/` 是数据库队列的表，只有用数据库队列的项目要，文件名连日期都照旧，几个项目才能共用一个队列库。
- `hello` 没有数据库：它的模板不按数据库、缓存、队列和自带命令取舍，生成时 `.drugox.yaml` 里记 `db: none`，`module new`、`migrate new` 看到它就拒绝。
- 样板里的功能标记（`//drugox:file`、`//drugox:if`、`elif`、`else`、`end`，SQL 用 `--`，TOML、YAML 用 `#`）按打开的功能留下或去掉代码：`module new` 打开 `crud`，再按 `--with-*` 参数和发布的程序有没有 `serve`（功能 `http`）打开别的，`--consume` 和 `module consumer add` 时只打开 `consume`（后者还按几处固定的写法改 `entry/consumer.go` 和两个测试，见 `cmd/drugox/internal/cli/module_consumer.go` 的 `sample` 开头的常量，样板改了那几处时一起改）；`module resource add` 只打开 `crud`，应用有 `serve` 时加上 `http`。源码是这些功能都打开时的样子，条件为假的那段（如 `drugox:else` 后面的）是注释掉的，生成时选中就去掉一层注释。profile 里不用功能标记。
- `module resource add` 把样板放进已有的模块时，把不带资源名的包级名字改成带资源名的（`HTTP` → `OrderItemHTTP`、`ErrNotFound` → `ErrOrderItemNotFound`），和业务无关的工具（`parseID` 等）模块已经有就不再加。两张表是 `cmd/drugox/internal/cli/module_resource.go` 的 `resourceRenamed`、`resourceShared`，要哪些文件在 `resourceFiles`：样板里包级的名字或者文件加了、改了时，`cmd/drugox/internal/cli` 的 `TestResourceNames` 会失败，跟着改这几处。
- 占位词 `drugox-project`、`drugox_project` 换成项目名和库名。

完整说明见包文档：`go doc ./templates`。

## 修改后检查

```bash
go test ./templates/...                         # TestProfilesInSync 检查各个 profile 的公共文件一致
go test -tags drugox_mysql ./templates/...     # 设置 IDB_TEST_MYSQL_DSN 时才跑 MySQL 的数据层测试
go test -tags drugox_postgres ./templates/...  # 同上，分别是 IDB_TEST_POSTGRES_DSN、
go test -tags drugox_sqlserver ./templates/... # IDB_TEST_SQLSERVER_DSN、IDB_TEST_ORACLE_DSN，
go test -tags drugox_oracle ./templates/...    # 见 idbtest 包；Oracle 要 cgo
go test ./cmd/drugox/...                        # TestSourceMarkers 检查功能标记的写法，TestResourceNames 检查 module resource add 的改名表
go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/   # 生成各种项目，编译、测试，并按示例说明运行
```
