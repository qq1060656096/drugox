# 第 6 章 多馆运营：多租户

简体中文 | [English](06-multitenancy.en.md)

图书馆开了分馆，每个馆是一个租户：图书、读者、借阅规则各馆独立，互相看不到。这一章用 profile `tenant-db` 看租户怎么从请求一路走到数据库，开一个新馆，再把自己的模块改成分租户。

## 目标

- 知道请求、命令和消息怎么带上租户。
- 知道数据、消息和任务怎么按租户隔离。
- 开一个新馆。
- 把生成的模块改成分租户，知道共享库多租户和独立库多租户各要改什么。

## 前提

- 第 5 章（发件箱）：`tenant-db` 的模块和 `standard-queue` 相同。
- 这个 profile 会补上 `--queue database`，并带上租户库和按租户选库的 `internal/infra/idb`。`drugox new` 没有租户的参数，要每个租户一个库时就从这个 profile 开始。用 SQLite 时每个馆一个文件：`runtime/tenant_a.db`、`runtime/tenant_b.db`。

## 步骤

1. 生成项目并初始化：

   ```bash
   drugox new library-tenant-db --profile tenant-db --mod-path example.com/library
   cd library-tenant-db
   make init      # 在每个馆的库里建表
   ```

2. 照生成项目 `README.md` 里“示例”一节的步骤跑一遍：
   - 两个馆的数据 ID 相同，书名和借阅规则不同；
   - 交替查询两个馆的图书 1，各自返回自己的书名；
   - 请求没带租户，或者带的租户不存在，都返回 400。

3. 读配置：租户从哪里来。`config/config.yaml` 的 `tenant` 段：
   - `resolvers: [header]`、`header: x-tenant-id`：从请求头取租户 ID，放进 ctx；
   - `required: false`：识别不出租户也放行，由分租户的模块拒绝，所以不分租户的接口照常可用。

   命令行用 `--tenant-id` 指定租户。消息的租户写在 `x-tenant-id` header 里：发送时从 ctx 取，处理时放回 ctx。

4. 读代码：按租户选库。每个模块在 `data` 包用常量 `Tenancy` 声明数据怎么按租户分开，这个示例里三个模块都是 `idb.TenantDBs`。读写经过 `internal/infra/idb`，它用 ctx 里的租户 ID 选库 `tenant_<租户 ID>`。下面三种情况都返回 `idb.ErrUnknownTenant`，HTTP 返回 400：
   - ctx 里没有租户；
   - 租户 ID 不合规；
   - 这个租户没有库。

   租户 ID 的规则写在 `idb/tenant.go` 的 `TenantID` 里，只能用小写字母、数字和 `_`。这条规则是项目自己定的，可以改。

5. 读代码：任务也按租户分开。任务 `notice:relay` 用 `idb.Tenancy` 的 `Each` 逐个馆执行。项目里的模块都不用缓存；分租户的模块要缓存时用缓存 bin `tenant`（`data.Tenancy.CacheBin()`），key 里自动带上租户 ID，两个馆的图书 1 不会串，见 [mcache：按租户隔离](../../mcache/README.md#按租户隔离)。

6. 开一个新馆 `c`。SQLite 每个租户是租户分组 `database.tenant` 里的一个连接，照着 `tenant_b` 加一个：

   ```yaml
       tenant_c:
         driver: sqlite
         dsn: "runtime/tenant_c.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
         max_open_conns: 1
   ```

   然后建表，试一下：

   ```bash
   make init                                                       # 在 tenant_c 里建表
   go run ./cmd/app book add --tenant-id c --isbn 9780132350884 --title "Branch c: Clean Code"
   go run ./cmd/app book list --tenant-id zzz                      # 错误：租户不存在
   ```

   正在运行的 `serve` 和消费者要重启，才会加载新配置。

7. 给自己的模块分租户。`module new` 生成的模块不分租户，也没有分租户的参数：表在共享业务库（`database.default`）里，直接用 `mdb.Default.DB(ctx)` 读写，不经过 `idb`。要分租户时手工改成经过 `idb` 读写，在 `data` 包里用常量 `Tenancy` 声明数据在哪，写法照本项目的 book 模块。同一个项目里三种可以混用：

   | 模块的 `data.Tenancy` | 数据在哪 | 要改的 |
   | --- | --- | --- |
   | 没有（生成的模块，不经过 `idb`） | 共享业务库，所有租户看到同一份 | — |
   | `idb.TenantRows` | 共享业务库，表多一列 `tenant_id`，读写都按当前租户过滤 | 数据层、组装、入口和测试改成经过 `idb`；表加列和索引；读写按租户过滤，新建时填上租户 |
   | `idb.TenantDBs` | 当前租户自己的库，表里没有 `tenant_id` | 数据层、组装、入口和测试改成经过 `idb`；迁移移到 `migrations/tenant/` |

   生成一个发票模块，改成和图书一样每个馆一个库：

   ```bash
   drugox module new invoice      # 表在共享业务库，迁移在 migrations/default/
   go doc ./internal/infra/idb            # “把模块改成分租户”一节：每一步改哪几行
   ```

   改成 `idb.TenantDBs` 一共 6 步。每一步改哪几行、换成什么，写在 `internal/infra/idb` 包文档的“把模块改成分租户”一节，照着它改；这里只列每一步做什么：

   1. `data/data.go` 加上 `const Tenancy = idb.TenantDBs`。
   2. `data/invoice.go` 把 `mdb.Default.DB(ctx)` 换成 `Tenancy.DB(ctx)`。事务用 `Tenancy.Transaction`。
   3. `module.go` 给路由挂 `data.Tenancy.Middleware(a.DB)`。命令用 `idb.Flags` 加 `--tenant-id`，把 `data.Tenancy.Command(a)` 传给命令入口。
   4. `entry` 在执行命令时调用传入的函数取得上下文，处理租户错误。消费者用 `data.Tenancy.Consumer`，任务用 `data.Tenancy.Each`。
   5. 迁移：从 `migrations/default/` 移到 `migrations/tenant/`，序号接在已有的后面。
   6. 测试：`data` 包的测试换成用 `internal/infra/idb/idbtest`，它按 `Tenancy` 建库、给出带租户的 ctx。

   第 5 步在这个项目里是把还没执行的迁移接在租户库已有的三个后面：

   ```bash
   f=$(ls migrations/default/*.invoice.sqlite.sql)
   mv "$f" "migrations/tenant/000004${f#*000001}"   # 000001_… 改成 000004_…
   rmdir migrations/default                         # 这个项目里它空了；空的分组目录编译不过
   ```

   6 步都改完后检查、建表，试一下：

   ```bash
   make check                                       # 格式、vet、lint、单元测试
   make init                                        # 在每个馆的库里建表
   go run ./cmd/app invoice create --tenant-id a --name Desk
   go run ./cmd/app invoice list --tenant-id b      # "total": 0：租户 b 看不到租户 a 的数据
   go run ./cmd/app invoice list                    # 错误：缺少租户，用 --tenant-id 指定
   ```

   每个分组的迁移序号要连续，所以模块一生成就改最省事；已经在共享业务库执行过的迁移不要移。

   改成 `idb.TenantRows` 时迁移留在 `migrations/default/`，另外要动表结构和查询，步骤在包文档的同一节。这种模块的读写都从 `data` 包的 `rows()` 开始，由它加上 `tenant_id = 当前租户`；后来加的查询也要从 `rows()` 开始：`idb` 不会替你加条件，漏掉了就会读写到别的租户的行。

## 进一步了解

- **请求里的租户只是客户端选的**：它只用来选库，不是访问授权。鉴权中间件要核对当前用户是不是属于这个租户，不属于时返回 403，见 [mtenant：业务自己确定的租户](../../mtenant/README.md#业务自己确定的租户)。
- **别的识别方式**：子域名、查询参数、路径，见 [mtenant：识别方式](../../mtenant/README.md#识别方式)。
- **部署时开新租户**：MySQL、PostgreSQL、SQL Server、Oracle 上怎么建库，只给新库执行迁移，以及新库什么时候能用，见[部署和运维：新租户的库](../guides/deploy.md#新租户的库)。
- **多个租户合用几个业务库**：商家自己注册、登录后用 token 访问，见[从零做一个 SaaS](../saas/README.md)。
- **按租户切库的细节**：几个租户库怎么共用一个连接池，见 [mdb：多租户](../../mdb/README.md#多租户)。

## 相关概念

- [架构概览：租户从请求走到库](../architecture.md#租户从请求走到库)：租户 ID 怎么进来、经过哪几层、在哪里落库。
- [mtenant](../../mtenant/README.md)：识别请求里的租户 ID 的中间件。

上一章：[第 5 章 可借提醒：发件箱和后台任务](05-outbox.md) · 下一章：[第 7 章 上线](07-ship.md)
