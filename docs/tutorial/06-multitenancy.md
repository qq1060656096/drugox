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
- 这个 profile 会补上 `--queue database`，并带上租户库和按租户选库的 `internal/infra/idb`。`drugox new` 没有租户的参数，要每个租户一个库时就从这个 profile 开始；已经有项目的，看[已有的单租户项目改成多租户](#已有的单租户项目改成多租户)。用 SQLite 时每个馆一个文件：`runtime/tenant_a.db`、`runtime/tenant_b.db`。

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

4. 跟着分馆 `a` 的请求看一次选库。图书、借阅、提醒三个模块都在 `data` 包声明 `const Tenancy = idb.TenantDBs`。

   - 租户中间件把 `a` 放入请求上下文。这个本地示例直接读取请求头。实际部署时，选库前还要校验调用者是否有权访问这个租户。
   - `data.Tenancy.Middleware(a.DB)` 为这次请求选定 `database.tenant.tenant_a` 连接。`module.go` 把 `data.Tenancy` 传给服务构造函数。`service` 用 `s.tenancy.Transaction` 开启事务，把回调的上下文传给用例和钩子。仓储始终调用 `Tenancy.DB(ctx)`。
   - 缺少租户、格式无效或没有配置对应的连接，HTTP 都返回 400，不会回退到共享库。`idb.TenantID` 只接受 1 到 56 个小写字母、数字或下划线。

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

7. 给自己的模块分租户。`module new` 生成的模块不分租户，也没有分租户的参数：表在共享业务库（`database.default.default`）里，直接用 `mdb.Default.DB(ctx)` 读写，不经过 `idb`。要分租户时手工改成经过 `idb` 读写，在 `data` 包里用常量 `Tenancy` 声明数据在哪，写法照本项目的 book 模块。同一个项目里三种可以混用：

   | 模块的 `data.Tenancy` | 数据在哪 | 要改的 |
   | --- | --- | --- |
   | 没有（生成的模块，不经过 `idb`） | 共享业务库，所有租户看到同一份 | — |
   | `idb.TenantRows` | 共享业务库，表多一列 `tenant_id`，读写都按当前租户过滤 | 数据层、组装、入口和测试改成经过 `idb`；表加列和索引；读写按租户过滤，新建时填上租户 |
   | `idb.TenantDBs` | 当前租户自己的库，表里没有 `tenant_id` | 数据层、组装、入口和测试改成经过 `idb`；迁移移到 `migrations/tenant/` |

   生成一个发票模块，改成和图书一样每个馆一个库：

   ```bash
   drugox module new invoice      # 表在共享业务库，迁移在 migrations/default/
   go doc ./internal/infra/idb            # “把模块改成分租户”一节：选库和测试示例
   ```

   对照 book 模块和 `idb` 的包文档完成下面六步。代码路径相对于 `internal/module/invoice/`。

   1. 在 `data/data.go` 导入 `"example.com/library/internal/infra/idb"`，声明 `const Tenancy = idb.TenantDBs`。
   2. 在 `data/invoice.go` 把每处 `mdb.Default.DB(ctx)` 换成 `Tenancy.DB(ctx)`，删掉 `mdb` 导入。在 `service/invoice.go` 把 `mdb` 的导入换成 `"example.com/library/internal/infra/idb"`。给 `InvoiceService` 加字段 `tenancy idb.Tenancy`，给 `NewInvoiceService` 加第二个参数 `tenancy idb.Tenancy`，构造时填入 `tenancy: tenancy`。把 `UpdateInvoice` 里的 `mdb.Default.Transaction` 改成 `s.tenancy.Transaction`。在 `module.go` 改用 `service.NewInvoiceService(uc, data.Tenancy)`。
   3. 在 `module.go` 导入 `idb`。`Boot` 保留 `a.DB == nil` 检查，去掉对 `a.DB.Default()` 的检查。把 `Routes` 和 `Commands` 两个字段替换为下面的代码。`data.Tenancy.Command(a)` 把选库推迟到真正执行命令时。

      ```go
      Routes: func(r chi.Router, a *app.App) {
          entry.NewHTTP(svc).Routes(r.With(data.Tenancy.Middleware(a.DB)))
      },
      Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
          cmd := entry.Command(lctx, data.Tenancy.Command(a), func() *service.InvoiceService { return svc })
          idb.Flags(lctx, cmd, data.Tenancy)
          return []*cobra.Command{cmd}
      },
      ```

   4. 在 `entry/cmd.go` 的 `Command`、`createCommand`、`getCommand`、`listCommand` 签名中，给 `lctx` 和 `svc` 之间加一个参数 `commandContext func(*cobra.Command) (context.Context, error)`。在 `cmd.AddCommand` 里把 `commandContext` 作为第二个参数传给三个子命令。把每个 `RunE` 里的 `ctx := cmd.Context()` 换成下面几行。

      ```go
      ctx, err := commandContext(cmd)
      if err != nil {
          return err
      }
      ```

      中间件和命令选库函数会在调用服务前拒绝未知租户。后续读写返回的 `idb.ErrUnknownTenant`，参照 book 模块的 `httpError`、`cmdError` 处理。带消费者或任务的模块，还要分别用 `data.Tenancy.Consumer` 和 `data.Tenancy.Each`。

   5. 回到项目根目录，把**尚未执行**的迁移接在租户库已有的三个迁移后面。

      ```bash
      for f in migrations/default/000001_*.invoice.sqlite.sql; do
        mv "$f" "migrations/tenant/000004${f#*/default/000001}"
      done
      rmdir migrations/default
      ```

   6. 在 `entry/cmd_test.go`、`entry/http_test.go`、`service/invoice_test.go` 导入 `idb`。使用内存仓储时，给 `NewInvoiceService` 加第二个参数 `idb.NoTenant`，保留已有的默认库测试辅助函数。`TestUpdateInvoiceRollback` 用真实仓储，第二个参数传 `data.Tenancy`。把 `mdb` 导入换成 `tenanttest "example.com/library/internal/infra/idb/idbtest"`，开头两行改为 `dbs := tenanttest.Open(t, data.Tenancy)` 和 `ctx := tenanttest.Context(t, dbs, data.Tenancy)`。

      在 `entry/cmd_test.go` 给 `Command` 加上第二个参数 `idb.CommandContext`。在 `data/invoice_test.go` 删掉 `mdb` 的导入，把测试辅助包换成 `"example.com/library/internal/infra/idb/idbtest"`。将 `TestRepo` 开头的三行改成下面这样。

      ```go
      dbs := idbtest.Open(t, Tenancy)
      repo := NewInvoiceRepo()
      ctx := idbtest.Context(t, dbs, Tenancy)
      ```

   格式化并测试，再建表验证两个馆的发票互相隔离。

   ```bash
   gofmt -w internal/module/invoice
   make check                                       # 格式、vet、lint、单元测试
   make init                                        # 在每个馆的库里建表
   go run ./cmd/app invoice create --tenant-id a --name Desk
   go run ./cmd/app invoice list --tenant-id b      # "total": 0：租户 b 看不到租户 a 的数据
   go run ./cmd/app invoice list                    # 错误：缺少租户，用 --tenant-id 指定
   ```

   每个分组的迁移序号要连续，所以模块一生成就改最省事；已经在共享业务库执行过的迁移不要移。

   改成 `idb.TenantRows` 时迁移留在 `migrations/default/`，另外要动表结构和查询，步骤在包文档的同一节。这种模块的读写都从 `data` 包的 `rows(db)` 开始，由它加上 `tenant_id = 当前租户`；后来加的查询也要从 `rows(db)` 开始：`idb` 不会替你加条件，漏掉了就会读写到别的租户的行。

### 已有的单租户项目改成多租户

第 7 步要用到 `internal/infra/idb`，别的 profile 生成的项目里没有。先从 `tenant-db` 的参照项目拷过来，照第 7 步改模块，再把原来的数据交给第一个租户。下面以 `lite` 项目为例：原来的图书归租户 `a`，再开一个租户 `b`。动手前先备份数据库。

1. 在项目根目录生成参照项目，`--mod-path` 和 `--name` 同本项目，不是 SQLite 时加上 `--db <数据库>`。把 `idb` 拷过来：

   ```bash
   drugox new /tmp/ref --profile tenant-db --mod-path example.com/library --name library
   cp -R /tmp/ref/internal/infra/idb internal/infra/
   ```

2. 从参照项目的 `config/config.yaml` 拷 `database` 下的 `tenant` 分组和顶层的 `tenant` 段；要分租户的模块用了缓存时，再拷 `cache.bins.tenant`。把 `translations/zh-CN.toml` 里和租户有关的 6 条译文也拷过来。不是 SQLite 时，在 `.env` 和 `.env.example` 里加上 `DB_TENANT_A_DSN`、`DB_TENANT_B_DSN`。

3. 照第 7 步改每个要分租户的模块，迁移先不动。book、lending 和参照项目里的是同一个模块，可以对照着改：

   ```bash
   diff -ru internal/module/book /tmp/ref/internal/module/book
   ```

   改好后 `go vet ./...` 和 `make test` 都要通过。

4. 迁移和数据。所有模块都分租户时，原来的库整个交给租户 `a`，不用搬数据：

   - 迁移移到租户分组：

     ```bash
     git mv migrations/default migrations/tenant
     ```

   - 停掉所有进程，让 `tenant_a` 连到原来的库。MySQL 等把 `DB_TENANT_A_DSN` 写成原来的 DSN，连接名才决定是哪个租户，库名不用改；SQLite 复制一份文件：

     ```bash
     cp runtime/app.db runtime/tenant_a.db
     ```

   - 在租户 `a` 的库里，把迁移记录改到 `tenant` 分组。漏了这一步，`make init` 会把建表的迁移再执行一遍，报表已经存在：

     ```sql
     UPDATE mmigrate_applied SET group_name = 'tenant' WHERE group_name = 'default';
     ```

   - 其他租户的库先建好，再执行 `make init` 建表。SQLite 的文件会自动建。

5. 看一下结果：原来的图书只有租户 `a` 能看到，不带租户的请求返回 400。

   ```bash
   go run ./cmd/app book list --tenant-id a
   go run ./cmd/app book list --tenant-id b         # "total": 0
   ```

改之前先让客户端都带上 `x-tenant-id: a`：旧版本不认这个请求头，多带了没有影响；切换后没带的请求都会失败。

只有一部分模块分租户时，原来的库留作共享业务库，第 4 步换成下面的做法：

- `migrations/default/` 里执行过的迁移不要移动。把要分租户的模块的迁移**复制**到 `migrations/tenant/`，从 `000001` 起连续编号，执行 `make init`，在每个租户库里建出空表。
- 停掉所有进程，把原来的行连同 ID 搬进租户 `a` 的库：

  ```sql
  -- MySQL
  INSERT INTO tenant_a.books SELECT * FROM library.books;
  -- SQLite：用 sqlite3 打开 runtime/tenant_a.db 执行
  ATTACH 'runtime/app.db' AS shared;
  INSERT INTO books SELECT * FROM shared.books;
  ```

- 确认没问题后，再给 `default` 分组新增一个迁移删掉旧表。这个模块在两个分组里都有迁移了，`migrate new` 要用 `--group` 说明加在哪一组。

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
