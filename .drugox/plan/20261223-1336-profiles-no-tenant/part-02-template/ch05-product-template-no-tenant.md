---
id: ch05
title: 模块样板 product 不分租户
part: 2
depends_on: [ch03]
status: done
touches:
  - templates/module/internal/module/product/**
  - templates/module/internal/infra/idb/**
  - templates/module/migrations/**
  - cmd/drugox/internal/cli/module_new.go
  - cmd/drugox/internal/cli/features.go
  - cmd/drugox/internal/cli/module_new_test.go
  - cmd/drugox/internal/cli/module_new_unix_test.go
  - cmd/drugox/internal/cli/features_test.go
  - cmd/drugox/internal/cli/generate_test.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
verify:
  - test -z "$(gofmt -l templates cmd)"
  - go build ./...
  - go vet ./...
  - go vet -tags e2e ./cmd/...
  - test ! -e templates/module/internal/infra/idb
  - test -z "$(grep -rli 'tenan\|租户\|internal/infra/idb"' templates/module/internal)"
  - go test -count=1 ./templates/... ./cmd/drugox/internal/cli/
  - go test -count=1 -tags drugox_mysql ./templates/module/...
  - go test -count=1 -tags drugox_postgres ./templates/module/...
  - go test -count=1 -tags drugox_sqlserver ./templates/module/...
  - go test -count=1 -tags drugox_oracle ./templates/module/...
---

## 目标

`drugox module new` 的样板 `templates/module/internal/module/product` 不再有任何多租户的东西：直接用应用的默认库，仓储收 `*gorm.DB`。`module new` 不再要求项目里有 `internal/infra/idb`。做完后，用它在任何带数据库的项目里生成的模块都不经过 `idb`。

## 背景

- 前面已做完：共享业务库分组叫 `default`（常量 `templates.DefaultGroup`），样板的迁移在 `templates/module/migrations/default/`；`templates/module/internal/infra/idbtest` 是不分租户的测试连库工具（第 3 章，先读它的包文档）。
- 样板现在经过 `idb` 的地方（`templates/module/internal/module/product/`）：
  - `data/data.go`：`const Tenancy = idb.NoTenant`、接口 `DB`（`Use`、`Transaction`、`Each`）、`NewData(db, cache)`。
  - `data/product.go`：读写都在 `db.Use(ctx, func(tx *gorm.DB) error {...})` 里；`idb.CacheError`。
  - `module.go`：`a.Cache.Bin(data.Tenancy.CacheBin())`、`data.NewData(idb.New(a.DB, data.Tenancy), cache)`、`idb.Flags(lctx, cmd, data.Tenancy)`。
  - `entry/cmd.go`：`idb.CommandContext(cmd)`、`idb.ErrUnknownTenant`、`idb.TenantMessage`；`entry/http.go`、`entry/consumer.go` 同样认 `idb.ErrUnknownTenant`。
  - `entry/doc.go`、`service/doc.go`、`data/doc.go` 的包文档提到租户。
  - 测试 `entry/cmd_test.go`、`entry/consumer_test.go`、`data/product_test.go` 用 `idb/idbtest`。
- 样板带功能标记（`//drugox:file`、`//drugox:if`、`elif`、`else`、`end`），功能是 `crud`、`http`、`queue`、`consume`、`job`，规则在 `templates/doc.go` 的包文档“功能标记”一节。条件为假的分支在源码里是注释掉的；任务（`job`）那段现在用 `DB.Each` 逐库处理。`cmd/drugox/internal/cli` 的 `TestSourceMarkers` 检查标记的写法。
- 早期不经过 `idb` 的写法可以参考：`git show 'c00cb45^':profiles/lite/internal/module/article/module.go`、`.../data/article.go`（`data.NewArticleRepo(a.DB.MustDefault())`，仓储里 `r.db.WithContext(ctx)`）。分层、命名和文件组织保持现在的（`data.NewData`、`NewProductRepo`、`biz.ProductUsecase`、`service.ProductService`），不要退回早期的命名。
- `cmd/drugox/internal/cli/module_new.go`：
  - `checkModuleConfig` 先检查 `internal/infra/idb` 目录存在，再检查 `database.<分组>` 和 `cache.bins.default`。
  - 命令的长说明里有一句让用户照 `internal/infra/idb` 的包文档手工分租户。
- 命令行文字用 `mlang.T`，改了以后执行 `go generate ./cmd/drugox/internal/cli`，再补 `translations/zh-CN.toml`（见仓库根目录 `AGENTS.md`）。
- 已知的中途状态：端到端测试里手工分租户的用例（`cmd/drugox/e2e_business_test.go` 的 `tenantRowsByHand`、`tenantDBsByHand`）做完这一章后会失败，第 12 章修。这一章只要求它们能编译。

## 步骤

- [x] 5.1 数据层：`data/data.go` 去掉 `Tenancy` 和接口 `DB`，`Data` 直接放 `*gorm.DB` 和缓存；`data/product.go` 用 `db.WithContext(ctx)` 读写，事务用 `db.WithContext(ctx).Transaction`；去掉 `idb.CacheError`。
- [x] 5.2 组装：`module.go` 用 `a.DB.MustDefault()` 和 `a.Cache.Bin("default")`（或现有的等价写法），去掉 `idb.Flags`。
- [x] 5.3 入口：`entry/cmd.go` 直接用 `cmd.Context()`，去掉租户错误的分支；`entry/http.go`、`entry/consumer.go` 同样去掉。任务那段（`job` 功能）改成只处理默认库。各功能标记的分支都要改到，包括注释掉的分支。
- [x] 5.4 包文档（`doc.go`）和注释里不再提租户、`idb`。
- [x] 5.5 测试改用 `internal/infra/idbtest`（第 3 章的新包）。
- [x] 5.6 删掉 `templates/module/internal/infra/idb/`；`templates/module/migrations/embed.go` 的注释里提到租户的地方改掉。这个文件每个 profile 也各有一份、要求一字不差，所以只改到能通过对照测试的程度：如果改了以后和 profile 里的不一样，就先不改，在完成说明里写明留给第 8 章。（执行结果：`embed.go` 没改，留给第 8 章。）
- [x] 5.7 `module_new.go`：`checkModuleConfig` 去掉对 `internal/infra/idb` 的检查，其余检查保留；长说明里关于分租户的那句改成：生成的模块不分租户，表在默认库里。执行 `go generate` 并补译文。
- [x] 5.8 `cmd/drugox/internal/cli` 的测试跟着改：`module_new_test.go` 里断言 `idb` 导入、`const Tenancy` 的地方，“no idb” 这个用例，`features_test.go`、`generate_test.go` 里受影响的。

## 不要做

- 不要改 `templates/profiles/` 下的任何文件（图书模块在第 6、7 章改）。
- 不要改 `templates/profiles_test.go`、`templates/layout_test.go`。
- 不要改 `cmd/drugox/e2e*_test.go`，第 12 章改。
- 不要改教程和文档，第 11 章改。
- 不要提交、不要推送。

## 怎么算做完

- 样板目录里没有 `idb`，`templates/module/internal` 下搜不到“租户”和 `tenan`。
- `go test ./templates/...`：样板自己的测试通过，`TestModuleLayout` 通过。
- `go test ./cmd/drugox/internal/cli/`：`TestSourceMarkers` 通过，`module new` 在没有 `idb` 的项目里能生成，翻译完整。
- 四种数据库标签下样板的测试通过。
