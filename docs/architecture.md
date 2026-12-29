# 架构概览

这篇讲 drugox 的几部分怎么配合：命令行生成项目，应用内核运行项目，组件包各管一件事；一个请求、一条消息怎么从入口走到数据库。各部分的细节见文中链接的文档。

## 三个部分

| 部分 | 是什么 | 文档 |
| --- | --- | --- |
| `drugox` 命令行 | 脚手架：生成项目、模块和迁移，只在开发时用。项目的 `go.mod` 用 `tool` 指令固定它的版本，在项目里用 `go tool drugox` 运行 | [drugox 命令行](../cmd/drugox/README.md) |
| `app` | 应用内核：按配置创建组件，按顺序启动、关闭模块，提供 `serve`、`migrate`、`queue` 等命令 | [app](../app/README.md) |
| `m` 开头的组件包 | 每个包管一件事：配置、日志、数据库、迁移、缓存、消息队列、任务、HTTP、校验、翻译、租户；可以不经过 `app` 单独用 | [组件参考](README.md#组件参考) |

生成的项目在运行时只依赖 `app` 和组件包。代码生成出来就属于项目，可以随意改，drugox 以后不会再动它。

## 生成的项目

```text
cmd/app/main.go            入口：调用 app.Main，在 Modules 里逐个注册模块
config/config.yaml         配置：组件的段和模块的段
internal/module/<模块>/     业务模块，一个模块一个目录
internal/infra/idbtest/    给模块的测试准备数据库和缓存
migrations/<分组>/          项目级的数据库迁移，每个数据库分组一条序号线
translations/              项目级翻译，可以覆盖框架和模块的译文
docs/agent/                给 AI 编程助手看的说明，AGENTS.md 是索引
```

这是带数据库的项目。多租户的 profile `tenant-db`、`saas` 都用 `internal/infra/idb/` 按租户选库。在 `saas` 中，`idb` 还通过上下文传递公共库、业务库和事务，见[租户从请求走到库](#租户从请求走到库)；profile `hello` 的项目没有数据库，也就没有 `internal/infra/`、`migrations/` 和 `docs/agent/`，`main.go` 里不传 `Migrations`。`wecom-bot` 的 `internal/infra/` 里多了执行 agent CLI 的 `iagent` 和企业微信的客户端 `iwecom`，另有放资料的 `knowledge/`。

`main.go` 只做一件事：

```go
func main() {
	app.Main(app.Options{
		Modules:    []app.Module{book.Module(), lending.Module()}, // 注册顺序就是启动顺序
		Migrations: migrations.FS,
	})
}
```

没有目录扫描、注册表或 `init()` 副作用：模块是显式写进去的，被依赖的排在前面。

## 应用内核和模块

模块用一个 `app.Module` 声明：名字、依赖的模块、翻译，以及几个回调：

| 字段 | 什么时候调用 | 做什么 |
| --- | --- | --- |
| `Boot` | 启动时，按注册顺序 | 取 `a.DB`、`a.Cache`、`a.Queue` 等组件，组装模块的服务 |
| `Routes` | 所有模块 `Boot` 之后 | 在模块自己的路由分组上注册 HTTP 接口 |
| `Commands` | 构建命令行时 | 返回模块的子命令 |
| `Jobs` | `job list`、`job run` | 返回模块的任务 |
| `Consumers` | 创建消息队列时 | 返回模块的消费者：配置里的消费组和处理它的函数，由 app 注册 |
| `Shutdown` | 关闭时，按注册顺序的倒序 | 释放 `Boot` 里申请的资源 |

应用的生命周期分四步（[app：生命周期](../app/README.md#生命周期)）：

1. `New`：读配置，一次校验所有段 → 按配置创建组件（没配 `database` 段就没有数据库，其他同理）→ 注册消费者 → 装配路由。
2. `Boot`：Ping 数据库和 Redis → 按顺序调用模块的 `Boot`，再调用 `Routes`。
3. `Run`：启动 HTTP 服务（`serve`）。
4. `Shutdown`：优雅关闭 HTTP 服务 → 倒序调用模块的 `Shutdown` → 按创建的倒序关闭组件。

不同的命令走到不同的步：`serve` 走完四步；`queue consumer run`、`job run` 不启动 HTTP；`migrate`、`config check` 等只 `New`、不 `Boot`。详见 [app：命令行](../app/README.md#命令行)。

## 模块内的分层

`module new` 生成的模块参考 Kratos 分成四个包，图书示例的模块也一样（profile `hello` 的 hello 模块只有一个处理器，不分层；`wecom-bot` 的 bot 模块没有自己的表，只有 `entry` 和 `service`），依赖方向是：

```text
entry → service → biz ← data
```

| 层 | 放什么 | 不做什么 |
| --- | --- | --- |
| `entry` | 各种调用方的入口：`http.go`（HTTP 接口）、`cmd.go`（命令行）、`consumer.go`（消息消费者）；把输入转成 service 的 Input，按调用方的方式输出结果和错误 | 可引用业务错误和枚举，不调用用例或仓储，不写业务规则 |
| `service` | `XxxService` 按需开启事务，把 Input 转成 biz 的 Params 调用 usecase，再把返回的业务对象转成 Output；方法如 `CreateOrder` 收 `*CreateOrderInput`、返回 `*OrderOutput`，只要一个 ID 的方法直接收 id | 不取库，不引用 data、GORM、HTTP 和命令行框架。业务校验交给 biz，消息格式可在 service 校验 |
| `biz` | 业务对象（如 `Order`）和造它的工厂 `NewOrder`、各方法的参数（如 `CreateOrderParams`）、存取接口 `XxxRepo`、业务规则 `XxxUsecase`；校验、整理、默认值都在这里，usecase 的方法收 Params、返回业务对象 | 不依赖 HTTP 和数据库；业务对象不带标签 |
| `data` | `XxxRepo` 的实现：方法收发业务对象，表的一行是私有的 `record`；用 `mdb.Default.DB(ctx)` 取当前会话或事务。模块要缓存时也只在这一层做，别的层和别的模块不知道有缓存。`tenant-db` 里分租户的模块通过 `idb` 读写，`saas` 自带模块用 `idb.Public.DB(ctx)` 或 `idb.Business.DB(ctx)` 取库 | 不管理事务，只处理需要读库的判断（如查重）；`record` 不出现在别的层 |

模块的 `module.go` 只负责组装：`Boot` 里按 data → biz → service 创建，`Routes`、`Commands`、`Consumers` 把 entry 接上，`Jobs` 里的任务直接调用 service。跨模块通过导出的用例、专用接口（如 `book/stock`）或钩子协作，见[教程第 2 章](tutorial/02-module.md)。

普通操作透传 `ctx`。多步写入要一起提交，或者更新后要读回本次写入结果时，`service` 调用对应库的 `Transaction`。回调中把 `txCtx` 传给用例和跨模块接口，每个 `data` 用同一角色的 `DB(ctx)` 取库。失败时回滚，复查冲突用外层上下文。事务内直接读库，需要发消息或清除缓存时等最外层事务提交成功。见[跨模块事务](tutorial/04-transactions.md)。

## 配置

一个应用读一份 `config/config.yaml`（可以用 `--config` 换），值里的 `${VAR}`、`${VAR:-默认值}` 从环境变量或 `.env` 取：

- 顶层段是组件的段（`app`、`http`、`log`、`lang`、`tenant`、`database`、`redis`、`cache`、`queue`）和模块的段，模块的段名就是模块名，内容由模块自己解码。
- 不认识的段名、各段的解码和校验错误在启动时一次报出来，不会带着默认值悄悄启动。
- `config check` 不连任何服务，打印生效的配置，敏感值打码。

见 [app：配置](../app/README.md#配置)、[mconfig](../mconfig/README.md)。

## 数据和迁移

数据库按“分组 → 连接 → 库”组织（[mdb](../mdb/README.md)）。生成的项目用到下面几个分组：

| 分组 | 是什么 | 迁移 |
| --- | --- | --- |
| `default` | 业务库：它的 `default` 连接（配置里的 `database.default.default`）就是应用的默认连接 `a.DB.MustDefault()`，不分租户的模块的表都在这里。`tenant-db` 的项目里叫它共享业务库；`saas` 的项目里叫它公共库，放租户、账号、登录这些 | `migrations/default/` |
| `tenant` | 租户库，每个租户一个 `tenant_<租户 ID>`；只有 `drugox new --profile tenant-db` 的项目有 | `migrations/tenant/`，对每个租户库各执行一遍 |
| `business` | 业务库，有好几个，结构都一样，一个库里放好几家租户；只有 `drugox new --profile saas` 的项目有 | `migrations/business/`，对每个业务库各执行一遍 |
| `queue` | 数据库队列的消息和消费进度，和业务库分开；只有 `--queue database` 的项目有 | `migrations/queue/` |

profile `hello` 的项目没有数据库，没有 `database` 段，也没有迁移。

迁移是项目级的，不属于某个模块：每个分组一条序号线，文件名里带着模块名和数据库驱动，如 `000002_20261214_create_orders.order.mysql.sql`，`migrate up` 按序号执行。见 [mmigrate：迁移文件](../mmigrate/README.md#迁移文件)、[app：数据库迁移](../app/README.md#数据库迁移)。

## 租户从请求走到库

多租户只在两种 profile 的项目里，做法不同：

| | `--profile tenant-db` | `--profile saas` |
| --- | --- | --- |
| 数据怎么分 | 每个租户一个库 `tenant_<租户 ID>` | 几个结构一样的业务库，一个库放好几家租户，每张表有 `tenant_id` |
| 租户从哪来 | 请求头 `x-tenant-id`、命令的 `--tenant-id`；鉴权要项目自己加 | 登录后的 token；请求头里的租户不看 |
| 怎么找到库 | 按租户 ID 拼库名 | 查公共库里租户记的库名 `tenant.db_name` |
| 怎么开通租户 | 人工建库、写配置 | 注册时自动建，并分一个业务库 |
| 适合 | 租户不多，要彼此隔得最开 | 租户很多、大多不大，要自己注册 |

两种项目都有 `internal/infra/idb`，名字一样，代码不同。别的项目和 `module new` 生成的模块不分租户，直接读写应用的默认库，这一节讲的它们都用不上。生成器没有租户的参数：框架只负责把租户带到每一层、安全地切库，数据怎么按租户分开是项目的代码。

### 每个租户一个库：tenant-db

`tenant-db` 的项目另有配置的 `tenant` 段和缓存 bin `tenant`。分租户的模块经过 `idb` 读写，在 `data` 包里用常量 `Tenancy` 声明数据怎么按租户分开；同一个项目里几种可以混用：

| 模块的 `Tenancy` | 哪些模块 | 数据在哪 |
| --- | --- | --- |
| 没有，不经过 `idb` | `module new` 生成的模块 | 共享业务库（`database.default`），所有请求看到同一份 |
| `idb.TenantRows` | 手工改的模块 | 共享业务库，表有 `tenant_id` 列，模块的仓储按当前租户过滤（见下面第 3 步） |
| `idb.TenantDBs` | profile `tenant-db` 的图书模块，手工改的模块 | 当前租户自己的库，表里不用 `tenant_id` |

把生成的模块改成分租户要手工改数据层、服务的事务入口、组装、入口、迁移和测试，概述见[教程第 6 章](tutorial/06-multitenancy.md)，每一步怎么改在项目 `internal/infra/idb` 的包文档里。

当前租户放在 ctx 里，一路往下传：

1. **进来**：HTTP 请求由配置的 `tenant` 段挂的租户中间件识别（[mtenant](../mtenant/README.md)），默认看请求头 `x-tenant-id`；分租户的模块的命令用 `--tenant-id`（`idb.Flags` 加的参数）；消息处理时由 mqueue 从消息的 `x-tenant-id` header 放回 ctx。框架只检查租户 ID 的格式，ID 还要满足什么由项目定：`tenant-db` 的项目写在 `idb.TenantID` 里。请求里的租户只是客户端选的，不是访问授权：示例未实现用户鉴权，上线前要加中间件核对登录用户所属的租户，不一致时返回 403，见 [mtenant：业务自己确定的租户](../mtenant/README.md#业务自己确定的租户)。
2. **经过**：`module.go` 把 `data.Tenancy` 传给服务构造函数。`service` 用 `s.tenancy.Transaction` 开启事务，`biz` 把回调收到的 `ctx` 传下去。普通操作传原来的 `ctx`。entry 把认不出租户的错误 `idb.ErrUnknownTenant` 转成自己的输出（HTTP 400、命令行的错误）。
3. **落库**：分租户的模块的 data 层通过 `idb` 读写，`idb` 按 `Tenancy` 选库：`TenantRows` 用共享业务库；`TenantDBs` 在入口绑定 `tenant.tenant_<租户 ID>`，仓储用 `Tenancy.DB(ctx)` 取库。`idb` 只选库，不给查询加条件：`TenantRows` 的过滤由模块自己做，照 `idb` 包文档改出来的仓储，读写都从 `data` 包的 `rows()` 开始，它加上 `tenant_id = 当前租户`，新建记录时填上 `tenant_id`。自己加的查询、Join、原生 SQL 也要从 `rows()` 开始，否则会读写到别的租户的行；审查单库多租户的模块时，重点看有没有不经过 `rows()` 的读写。分租户的模块在 ctx 里没有租户、租户 ID 不合法或这个租户没有库时，返回 `idb.ErrUnknownTenant`：HTTP 返回 400，消息处理不再重试。
4. **缓存和日志**：分租户的模块要用缓存时用按租户隔离的缓存 bin `tenant`，key 里自动带上租户 ID；识别出租户后，这次请求的日志（包括访问日志）和处理消息时的日志都带着 `x-tenant-id`。

发消息时 ctx 里的租户 ID 随消息带走，所以消费者处理时还在同一个租户下。

### 几家合用一个业务库：saas

模块同样在 `data` 包里用常量 `Tenancy` 声明数据放在哪：

| 模块的 `Tenancy` | 哪些模块 | 数据在哪 |
| --- | --- | --- |
| 没有 | `verification`、`tenants`、`oauth` | 通过 `idb.Public` 访问公共库，由模块自己决定按什么条件查 |
| 没有 | `module new` 生成的模块 | 直接访问公共库，不分租户 |
| `idb.TenantRows` | `account`、`roles`、`employees`、`apps` | 公共库，表有 `tenant_id` 列，仓储按当前租户过滤（`apps` 的应用、依赖两张表是平台的数据，不分租户） |
| `idb.TenantShards` | `goods`，手工改的模块 | 当前租户的业务库（`business` 分组），表有 `tenant_id` 列，仓储按当前租户过滤 |

1. **请求入口**由 `app` 绑定默认库，`idb.Public` 与 `mdb.Default` 表示同一角色。`oauth.RequireLogin` 验证 access token，查租户和账号状态，用 `mtenant.WithID` 把 token 里的租户 ID 放进 ctx。没有登录或 token 过期返回 401，租户、账号停用或租户到期返回 403。
2. **业务库路由**只挂在读写业务库的接口上。鉴权通过后，`idb.BusinessMiddleware(a.DB, business)` 用 `tenant.db_name` 在公共库的 `business_database` 查主机和端口。每个进程启动时从 `database.business.default.dsn` 解析默认业务库名和初始地址。默认库尚未登记时使用配置地址，登记后启动和迁移也优先使用登记地址。其他业务库首次访问时再打开。每个池都按实际库名注册，共用 `database.business.default` 的凭据。SQLite 按库名和目录定位文件。多个租户可复用同一个池。如果查询期间其他请求已更换同名池，且新池地址与查询结果不一致，`ResolveConn` 会重新查表，避免按过期地址开池。主机或端口改变时，新请求使用新池，进行中的请求继续用旧池，最后一个使用者释放后关闭旧池。
3. **读写和事务**都用同一套仓储。普通操作直接传 `ctx`，仓储用 `idb.Public.DB(ctx)` 或 `idb.Business.DB(ctx)` 取库，按 `tenant_id` 隔离租户。`service` 调用对应角色的 `Transaction`，用回调的子上下文传递事务。直接开 GORM 事务时，调用方需用 `WithDB(ctx, tx)` 显式绑定。父上下文和另一个库不受影响。
4. **日志**：`oauth.RequireLogin` 用 `mhttpx.WithLogAttrs` 加上 `x-tenant-id`，登录后这次请求的日志（错误、SQL、访问日志等）都带着它。没通过登录检查的请求（401、403）日志里没有租户。

注册时怎么分业务库、怎么把自己的模块放进业务库，见[从零做一个 SaaS](saas/README.md)。

## 生成器

| 命令 | 从哪里来 | 做什么 |
| --- | --- | --- |
| `drugox new` | `--profile` 选的那份完整项目 `templates/profiles/<名字>`，默认是空项目 `empty` | 整个复制：按 `--db`、`--cache`、`--queue` 渲染 `.tmpl` 文件，只留下所选数据库的驱动文件和迁移，把选择记在 `.drugox.yaml`。`hello` 没有数据库、缓存和队列，不接受这三个参数，记的是 `db: none` |
| `drugox module new` | 模块样板 `templates/module/internal/module/product` | 把 `product` 的各个词形换成新模块名，按 `--with-*` 和应用有没有 `serve` 留下或去掉代码，加迁移，在 `main.go` 里注册，`--with-queue` 时把队列配置加进 `config/config.yaml`；`--consume` 时只留下消费者，没有表和迁移。项目没有数据库（`db: none`）时拒绝 |
| `drugox module consumer add` | 同一份模块样板里只消费的那部分（和 `--consume` 一样） | 换好名字之后，把已有的模块里还没有的声明逐个抄进 `entry/consumer.go`、`service/event.go` 和测试，在 `module.go` 里注册，把 topic 和消费组加进 `config/config.yaml`；只插入，定不了注册位置时打印出来 |
| `drugox module resource add` | 同一份模块样板里增删改查的那部分（和不带 `--with-*` 的 `module new` 一样） | 换好名字、把会和模块已有的代码重名的名字带上资源名之后，放进已有模块的各层，加迁移和翻译文件里缺的译文，在 `module.go` 里接上；只插入，定不了位置时打印出来 |
| `drugox cache add`、`drugox queue add` | 项目的 profile，按现在的能力和加了缓存（或队列）之后的能力各渲染一遍 | 把两份的差别补进已有的项目：新文件直接建，已有的文件只在前后的行没变的地方改，定不了位置的打印出来。只给 `cache: none`、`queue: none` 的项目用；`cache add` 不改模块 |
| `drugox migrate new` | — | 在模块所在分组的序号线末尾加一个空的迁移文件，模块还没有迁移时放在 `default` 分组。项目没有数据库时拒绝 |

profile 和样板本身是能编译、能测试的 Go 代码。drugox 只提供这几种 profile 当起点，业务怎么做由项目自己决定，所以 profile 之间的不同直接写在各自的目录里，公共的文件各有一份。生成规则见 [templates：生成规则](../templates/README.md#生成规则)。生成只做一次，不会再合并：项目改过的代码，drugox 升级后也不会覆盖，见[升级 drugox](guides/upgrade.md)。
