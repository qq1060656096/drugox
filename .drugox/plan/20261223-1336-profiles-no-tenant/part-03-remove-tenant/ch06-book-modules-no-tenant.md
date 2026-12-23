---
id: ch06
title: book、bookimport 模块不分租户
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/lite/internal/module/book/**
  - templates/profiles/queue/internal/module/book/**
  - templates/profiles/queue/internal/module/bookimport/**
  - templates/profiles/standard/internal/module/book/**
  - templates/profiles/standard-queue/internal/module/book/**
  - .drugox/plan/20261223-1336-profiles-no-tenant/part-03-remove-tenant/ch06-book-modules-no-tenant.md
verify:
  - test -z "$(gofmt -l templates)"
  - go vet ./templates/profiles/lite/... ./templates/profiles/queue/...
  - test -z "$(grep -rl 'internal/infra/idb"' templates/profiles/lite/internal/module templates/profiles/queue/internal/module)"
  - test -z "$(grep -rl 'internal/infra/idb"' templates/profiles/standard/internal/module/book templates/profiles/standard-queue/internal/module/book)"
  - go test -count=1 ./templates/ ./templates/profiles/lite/... ./templates/profiles/queue/...
  - go test -count=1 -tags drugox_mysql ./templates/profiles/lite/... ./templates/profiles/queue/...
---

## 目标

`lite`、`queue`、`standard`、`standard-queue` 四个 profile 里的 `book` 模块，以及 `queue` 里的 `bookimport` 模块，不再有多租户的东西：直接用默认库，仓储收 `*gorm.DB`。四份 `book` 改完后一字不差。`saas` 的 `book` 不动。

## 背景

- 前面已做完：分组叫 `default`；每个 profile 有不分租户的 `internal/infra/idbtest`（第 3 章）；样板 `templates/module/internal/module/product` 已经改成不分租户（第 5 章）。**写法照样板**：先读样板的 `module.go`、`data/data.go`、`data/product.go`、`entry/cmd.go`、`entry/http.go` 和它们的测试，图书模块和样板用同样的文件组织和写法（`templates` 包的 `TestModuleLayout` 检查文件组织）。
- `book` 现在经过 `idb` 的地方，以 `templates/profiles/lite/internal/module/book/` 为例：
  - `data/data.go`：`const Tenancy = idb.NoTenant`、接口 `DB`、`NewData`。
  - `module.go`：`idb.Flags`、`a.Cache.Bin(data.Tenancy.CacheBin())`、`data.NewData(idb.New(a.DB, data.Tenancy), cache)`；导出的 `NewUsecase` 给别的模块用。
  - `entry/cmd.go`：`idb.CommandContext`、`idb.ErrUnknownTenant`、`idb.TenantMessage`；`entry/http.go` 同样。
  - 包文档 `data/doc.go`、`service/doc.go`，测试 `data/book_test.go`，翻译 `translations/zh-CN.toml` 里租户的提示。
- 同一个模块在几个 profile 里各有一份，`templates` 包的 `TestProfilesInSync` 要求它们一字不差（导入路径里的目录名除外）。`saas` 的模块目录已经整个放宽（第 4 章），所以 `saas` 的 `book` 保持原样不会让测试失败。
- **别的模块依赖 `book` 的这些导出**，第 7 章要改的 `lending`、`notice` 在用，名字和用法尽量不变：
  - `book/entry`：`CommandError(ctx, err)`、`PrintJSON`、`PathID`。
  - `book/biz`、`book/stock`、`book/data`（`lending`、`notice` 的测试用 `bookdata` 建数据）。
  - `book.NewUsecase(a)`。
  - 所以做完这一章，`standard`、`standard-queue` 里的 `lending`、`notice` 可能暂时编译不过（它们还在把 `idb` 的库传给 `book` 的数据层）。这是预期的，第 7 章修；这一章的验证只跑 `lite` 和 `queue`。
- 约定见仓库根目录 `AGENTS.md`：注释中文，字符串英文；模块的界面文字改了要更新模块的 `translations/zh-CN.toml`。

## 步骤

- [x] 6.1 先改 `lite` 的 `book`：数据层收 `*gorm.DB`；`module.go` 用 `a.DB.MustDefault()` 和缓存 bin `default`，去掉 `idb.Flags`；入口去掉 `--tenant-id` 和租户错误的处理；包文档、注释不提租户；测试改用 `internal/infra/idbtest`；`translations/zh-CN.toml` 里不再用的条目删掉。
- [x] 6.2 `lite` 的测试通过后，把 `book` 整个目录同步到 `queue`、`standard`、`standard-queue`，只把导入路径里的 `profiles/lite` 换成各自的目录名。同步前先比较原来四份是否本来就一样（应该一样），不一样的地方单独处理并在完成说明里写出来。
- [x] 6.3 `queue` 的 `bookimport` 同样改：它的数据层、入口、消费者里经过 `idb` 的地方，测试。
- [x] 6.4 把 `book` 导出的函数签名有变的地方列出来（如 `data.NewData` 的参数），写进这个文件末尾的“给第 7 章”，第 7 章要照着改 `lending`、`notice`。

## 不要做

- 不要改 `saas` 下的任何文件。
- 不要改 `lending`、`notice`（第 7 章），哪怕它们暂时编译不过。
- 不要删 `internal/infra/idb`，不要改配置、README、`docs/agent/`（第 8 章）。
- 不要改 `templates/profiles_test.go`。
- 不要提交、不要推送。

## 怎么算做完

- `lite`、`queue` 的模块，以及 `standard`、`standard-queue` 的 `book`，都不再导入 `internal/infra/idb`。
- `go test ./templates/`：四份 `book` 一字不差，文件组织和样板一致。
- `lite`、`queue` 自己的测试通过，MySQL 标签下也通过（没设 DSN 时连库的测试跳过）。

## 给第 7 章

`book` 改完后，`standard`、`standard-queue` 里 `lending`、`notice` 的非测试代码还能编译（`go build` 通过），编译不过的只有它们的测试：
`lending/data/lending_test.go`（把 `*idb.DB` 传给 `bookdata.NewData`）、`notice/service/notice_test.go`（用 `bookdata.Tenancy`）。照下面逐条改。

变了的：

- `book/data.Tenancy`：删了。原来写 `bookdata.Tenancy` 的地方（`idbtest.Open(t, bookdata.Tenancy)`、`idbtest.Cache(t, bookdata.Tenancy)`、`idbtest.Context(t, bookdata.Tenancy)`、`if bookdata.Tenancy != idb.TenantDBs`）都要去掉。
- `book/data.DB`（接口，有 `Use`、`Transaction`）：删了。
- `book/data.NewData`：原来是 `NewData(db DB, cache mcache.Cache) *Data`，现在是 `NewData(db *gorm.DB, cache mcache.Cache) *Data`。`db` 是没绑定 ctx 的默认库：模块里传 `a.DB.MustDefault()`，测试里传 `_, db := idbtest.Open(t)` 的 `db`；不能再传 `idb.New(a.DB, ...)` 或 `*idb.DB`。
- `book.NewUsecase(a *app.App) (*biz.BookUsecase, error)`：名字和签名没变；里面改成用 `a.DB.MustDefault()` 和缓存 bin `"default"`（`a.Cache.Bin("default")`），不再读 `data.Tenancy`。`lending`、`notice` 自己取缓存时也用 `a.Cache.Bin("default")`，和 `book` 是同一个 bin，`stock.Forget` 才删得到 `book` 的详情缓存。
- `book.Module()` 的 `Commands`：不再调 `idb.Flags`，`book` 命令没有 `--tenant-id` 了。
- `book/entry.Command`：各子命令的 `RunE` 用 `ctx := cmd.Context()`，不再调 `idb.CommandContext(cmd)`。
- `book/entry.CommandError(ctx, err) error`：名字和签名没变；行为少了一个分支，不再把 `idb.ErrUnknownTenant` 转成 `idb.TenantMessage` 的提示语（现在原样返回）。还处理的是 `*mvalid.Error`（各字段提示语用 `"; "` 连接）、`*biz.DuplicateError`、`biz.ErrNotFound`，其他原样返回。
- `book/entry` 的 `httpError`（没导出）：去掉了 `idb.ErrUnknownTenant` 转 400 的分支；`lending`、`notice` 自己的 `httpError` 里同样的分支也要删。
- `book/data` 的 `bookRepo.FindByID`：查库出错不再包 `idb.CacheError`，直接返回。
- `book/data` 的 `bookRepo.List`：查总数出错的错误信息从 `book: list: ...` 改成 `book: count: ...`（照样板）。
- `book` 的测试导入 `internal/infra/idbtest`（不是 `internal/infra/idb/idbtest`），写法是 `_, db := idbtest.Open(t)`、`idbtest.Cache(t)`、`ctx := t.Context()`；在测试里开事务写 `db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {...})`。`TestTenantsKeepTheirBooks` 删了。

没变的：

- `book/data.NewBookRepo(data *Data) biz.BookRepo`。
- `book/entry`：`PrintJSON(cmd, v)`、`PathID(r)`、`QueryInt(r, name)`、`NewHTTP`、`Command(lctx, svc)` 的签名。
- `book/stock` 整个包没动：`Take(tx, id)`、`Restore(tx, id)`、`Available(tx, id)` 收调用方的事务 `*gorm.DB`，`Forget(ctx, cache, id)`、`CacheKey(id)`。`lending` 里开事务改成 `r.data.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return stock.Take(tx, id) })`，`stock.Forget` 放在回调外面。
- `book/biz`、`book/service` 的类型和方法（只改了 `service/doc.go` 的包文档，去掉 `idb.ErrUnknownTenant` 一项）。
- `book/translations/zh-CN.toml`：没有租户的条目，没改（租户的提示语在 `idb` 自己的翻译里）。

`queue` 的 `bookimport`：`entry/consumer.go` 的 `consumeError` 去掉了 `idb.ErrUnknownTenant` 进死信的分支，只剩 `*mvalid.Error`；`notice` 的消费者照这样改。
