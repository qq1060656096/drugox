---
id: ch03
title: 让 idb 按 db_name 选库
part: 2
depends_on: [ch02]
status: done
touches:
  - templates/profiles/saas-shard/internal/infra/idb/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/infra/idb/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/internal/infra/idb/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/internal/infra/idb/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/internal/infra/idb/...'
---

## 目标

模块把租户放在 ctx 里，调用 `idb` 就能拿到这个租户所在的业务库，不用自己查租户表。

## 背景

- `saas-shard` 有一个公共库（`database.default.default`）和多个结构一样的业务库（`database.business`）。公共库的表 `tenant` 里，`tenant_id` 是主键，`db_name` 是这家租户的业务库的名字。表由第 2 章的迁移建好，在 `templates/profiles/saas-shard/migrations/default/`。
- `internal/infra/idb/` 现在只有第 1 章写的 `doc.go`。
- 写法照 `templates/profiles/saas/internal/infra/idb/`（`db.go`、`doc.go`、`tenant.go`、`idbtest/idbtest.go`、`idb_test.go`），但那边按 `tenant_<id>` 找库，这里按 `db_name` 找。
- SQLite 每个业务库是一个连接，连接名就是库名；别的数据库是一个连接上登记几个库（`db_names`）。`mdb` 的 `Conn(group, name)`、`Use(ctx, group, database, fn)`、`Targets(group)` 见 `mdb/manager.go`、`mdb/use.go`、`mdb/target.go`。
- SQLite 每个文件只开一个连接（`max_open_conns: 1`），占着公共库的连接再去查公共库会一直等。
- 租户 id 是表的自增主键，正整数。ctx 里用 `mtenant.WithID`、`mtenant.ID` 存取，是字符串。

## 步骤

- [x] 3.1 `db.go`：类型 `Tenancy` 有三个值，`String`、`Group` 照 `saas` 的写。

  | 值 | 用哪个库 | 谁来过滤 `tenant_id` |
  |---|---|---|
  | `NoTenant` | 公共库 | 不用 |
  | `TenantRows` | 公共库 | 模块自己 |
  | `TenantShards` | 当前租户所在的业务库 | 模块自己：一个业务库里有好几家 |

- [x] 3.2 `db.go`：`New(dbs, tenancy) *DB`，方法 `Tenancy`、`Use(ctx, fn)`、`Transaction(ctx, fn)`。`TenantShards` 时分三步：
  1. 用 `TenantID` 取 ctx 里的租户；
  2. 查公共库的 `tenant.db_name`，查完再往下走，不占着公共库的连接；
  3. 在 `business` 分组里先按连接名找，没有再用 `mdb.Manager.Use` 按库名切过去。
- [x] 3.3 `tenant.go`：`TenantID(ctx) (uint64, error)`，只认大于 0 的整数。
- [x] 3.4 错误分两种，不要混：
  - `ErrUnknownTenant`：ctx 里没有租户、不是正整数、租户表里没有这一行、`db_name` 是空的。
  - `ErrDatabaseNotConfigured`：租户记的库不在本进程的配置里。这是部署漏了配置，错误里带上库名。
- [x] 3.5 `Databases(dbs) ([]string, error)`：列出配置里的业务库名，排好序。登记业务库、注册分配业务库都用它。
- [x] 3.6 `doc.go` 写清：两种分租户各自什么时候用；`idb` 只选库，不替查询加条件，所以模块的读写都要从自己的 `rows()` 开始；租户由鉴权中间件放进 ctx，不从请求头来。
- [x] 3.7 `idbtest/idbtest.go`：
  - `Open(tb) *mdb.Manager`：建一个公共库、两个业务库 `shop_biz_01`、`shop_biz_02`，执行两个分组的迁移，不放数据。临时库用 `internal/infra/idbtest` 的 `Conn` 建。
  - `Seed(tb, dbs)`：直接用 SQL 放三个租户：1、2 在 `shop_biz_01`，3 在 `shop_biz_02`。
  - `Context(tb, tenantID uint64) context.Context`：带着这个租户的 ctx。
- [x] 3.8 `idb_test.go`：三种 `Tenancy` 用对了库；1、2 看到同一个库，3 看到另一个；两种错误各自的情形；`Transaction` 出错会回滚；`Use` 在每个库只有一个连接时不会卡住；不是 SQLite 时再测一遍按 `db_names` 切库。

## 不要做

- 不缓存 `db_name`：每次多查一次主键，先不优化。
- 不做 `Each`、`CacheBin`、`--tenant-id` 参数：现在没有后台任务、缓存和分租户的命令要用它们。
- 不检查租户停没停用、到没到期：那是鉴权的事（第 13 章）。
- 不改 `saas` 的 `idb`。

## 怎么算做完

- `go vet`（带标签的也跑）：五种数据库的测试辅助都能编译。
- `./templates/`：`idb` 目录在对照名单里登记对了。
- `./internal/infra/idb/...` 的测试：选库、出错、回滚都符合上面写的。
