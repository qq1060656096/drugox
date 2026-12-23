---
id: ch07
title: lending、notice 模块不分租户
part: 3
depends_on: [ch06]
status: done
touches:
  - templates/profiles/standard/internal/module/lending/**
  - templates/profiles/standard-queue/internal/module/lending/**
  - templates/profiles/standard-queue/internal/module/notice/**
verify:
  - test -z "$(gofmt -l templates)"
  - go build ./...
  - go vet ./templates/...
  - test -z "$(grep -rl 'internal/infra/idb"' templates/profiles/standard/internal/module templates/profiles/standard-queue/internal/module)"
  - go test -count=1 ./templates/...
  - go test -count=1 -tags drugox_mysql ./templates/profiles/standard/... ./templates/profiles/standard-queue/...
---

## 目标

`standard`、`standard-queue` 里的 `lending` 模块和 `standard-queue` 里的 `notice` 模块不再有多租户的东西。做完后，`lite`、`queue`、`standard`、`standard-queue` 四个 profile 的所有模块都不导入 `internal/infra/idb`，整个仓库重新能编译。`saas` 的模块不动。

## 背景

- 依赖第 6 章：这四个 profile 的 `book` 已经改成不分租户（直接用 `a.DB.MustDefault()`，仓储收 `*gorm.DB`）。第 6 章的任务文件末尾有一节“给第 7 章”，列了 `book` 导出的函数里签名变了的，先读它：`.drugox/plan/20261223-1336-profiles-no-tenant/part-03-remove-tenant/ch06-book-modules-no-tenant.md`。
- **写法照样板和 `book`**：`templates/module/internal/module/product`（第 5 章改好的）和 `templates/profiles/standard-queue/internal/module/book`。图书模块和样板用同样的文件组织（`templates` 包的 `TestModuleLayout`）。
- `lending`、`notice` 现在经过 `idb` 的地方，以 `templates/profiles/standard-queue/internal/module/` 为例：
  - `lending/module.go`：`a.Cache.Bin(data.Tenancy.CacheBin())`、`data.NewData(idb.New(a.DB, data.Tenancy), cache)`、`idb.Flags`。
  - `lending/data/data.go`、`notice/data/data.go`：`const Tenancy = idb.NoTenant`、接口 `DB`。
  - `lending` 的事务（借书、还书）在 `DB.Transaction` 里；发件箱和任务用 `DB.Each` 逐库处理。
  - `notice`：消费者处理消息时从消息头取租户；任务逐库处理。
  - 入口用 `bookentry.CommandError`、`bookentry.PrintJSON`、`bookentry.PathID`；测试用 `bookdata` 和 `idb/idbtest`。
- 测试连库用每个 profile 里不分租户的 `internal/infra/idbtest`（第 3 章）。
- 同一个模块在几个 profile 里各有一份，`templates` 包的 `TestProfilesInSync` 要求一字不差（导入路径里的目录名除外）；`saas` 的模块目录已经整个放宽（第 4 章）。
- 约定见仓库根目录 `AGENTS.md`：注释中文，字符串英文；模块的界面文字改了要更新模块的 `translations/zh-CN.toml`。

## 步骤

- [x] 7.1 在 `standard-queue` 里改 `lending`：数据层收 `*gorm.DB`，事务用 `db.WithContext(ctx).Transaction`；组装用 `a.DB.MustDefault()` 和缓存 bin `default`；逐库处理的地方改成只处理默认库；入口去掉 `--tenant-id`；包文档和注释不提租户；测试改用新的 `idbtest`。
- [x] 7.2 在 `standard-queue` 里同样改 `notice`，包括消费者和任务。消息头里的租户不再读写；如果发消息的地方原来带租户头，一并去掉。
- [x] 7.3 `standard-queue` 的测试通过后，把 `lending` 同步到 `standard`，只换导入路径里的目录名。同步前先比较原来两份的差别：`standard` 的 `lending` 没有发事件的部分时，保持它原有的差别，只同步这次的改动。
- [x] 7.4 全仓库 `go build ./...` 通过。

## 不要做

- 不要改 `saas` 下的任何文件。
- 不要改 `book`、`bookimport`（第 6 章已改好）；发现它们有问题时停下来说明。
- 不要删 `internal/infra/idb`，不要改配置、README、`docs/agent/`（第 8 章）。
- 不要改 `templates/profiles_test.go`。
- 不要提交、不要推送。

## 怎么算做完

- `standard`、`standard-queue` 的模块都不再导入 `internal/infra/idb`。
- `go build ./...`、`go vet ./templates/...` 通过。
- `go test ./templates/...`：所有 profile 和样板的测试通过，对照测试和布局测试通过。
- MySQL 标签下 `standard`、`standard-queue` 的测试通过。
