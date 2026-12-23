---
id: ch10
title: saas 的 idb 收尾
part: 4
depends_on: []
status: done
touches:
  - templates/profiles/saas/internal/infra/idb/**
  - templates/profiles/saas/config/config.yaml.tmpl
  - templates/profiles/saas/README.md.tmpl
  - templates/profiles/saas/README.en.md.tmpl
  - templates/profiles/saas/AGENTS.md.tmpl
  - templates/profiles/saas/.env.example.tmpl
verify:
  - test -z "$(gofmt -l templates/profiles/saas)"
  - go vet ./templates/profiles/saas/...
  - go vet -tags drugox_mysql ./templates/profiles/saas/...
  - go vet -tags drugox_postgres ./templates/profiles/saas/...
  - go vet -tags drugox_sqlserver ./templates/profiles/saas/...
  - go vet -tags drugox_oracle ./templates/profiles/saas/...
  - test "$(ls templates/profiles/saas/internal/infra/idb/idbtest/*.go | wc -l | tr -d ' ')" -le 2
  - grep -q 'MustDefault' templates/profiles/saas/internal/infra/idb/doc.go
  - go test -count=1 ./templates/ ./templates/profiles/saas/...
---

## 目标

`saas` 是唯一带多租户的 profile，它的 `internal/infra/idb` 收拾成自洽的样子：

- 分租户的测试工具 `idb/idbtest` 不再自带五种数据库的连库文件，改成调用公共的 `internal/infra/idbtest`。
- 包文档里“把模块改成分租户”一节，按“`module new` 生成的模块不经过 `idb`”重写。
- 配置和 README 里的说法统一：共享库是 `database.default`，租户库是 `database.tenant`。

## 背景

- `saas` 的三个模块 `book`、`lending`、`notice` 每个租户一个库：`data/data.go` 里 `const Tenancy = idb.TenantDBs`，经 `idb.New(a.DB, data.Tenancy)` 按 ctx 里的租户选库，命令行用 `--tenant-id`，认不出租户时返回 `idb.ErrUnknownTenant`。这些不变。
- `internal/infra/idb`：
  - `db.go`：`Tenancy`（`NoTenant`、`TenantRows`、`TenantDBs`）、`DB`（`Use`、`Transaction`、`Each`）。
  - `tenant.go`：`TenantID`、`Database`、`Tenants`、`Flags`、`CommandContext`、`CacheError`、`TenantMessage`。
  - `doc.go`：包文档，有一节“把模块改成分租户”；分组常量 `Group = "default"`（共享库）、`TenantGroup = "tenant"`。
  - `idbtest/`：`idbtest.go`（`Config`、`Open`、`Context`、`WithTenant`、`Cache`，都收 `idb.Tenancy`）加五个按构建标签分的连库文件。
- 公共的 `templates/profiles/saas/internal/infra/idbtest`（不分租户，六个带数据库的 profile 和样板里是同一份）：先读它的包文档，它导出了按数据库连库的函数，就是给这里复用的。
- **“把模块改成分租户”为什么要重写**：以前 `module new` 生成的模块也经过 `idb`，手工分租户只要把 `const Tenancy = idb.NoTenant` 改成别的值。现在生成的模块（样板在 `templates/module/internal/module/product`，先读）直接用 `a.DB.MustDefault()`、仓储收 `*gorm.DB`，没有 `Tenancy`。在 saas 项目里把这样一个模块改成每个租户一个库，要照 `book` 模块改几处。对照 `templates/module/internal/module/product` 和 `templates/profiles/saas/internal/module/book`，把差别写成能照着做的步骤，大致是：
  1. `data/data.go`：加 `const Tenancy = idb.TenantDBs`，`Data` 里的库换成 `idb` 的 `DB`。
  2. 仓储：读写包进 `db.Use(ctx, ...)`，事务用 `db.Transaction`。
  3. `module.go`：`idb.New(a.DB, data.Tenancy)`、缓存 bin 用 `data.Tenancy.CacheBin()`、命令加 `idb.Flags`。
  4. 入口：命令用 `idb.CommandContext`，HTTP 和命令把 `idb.ErrUnknownTenant` 转成 400 和提示。
  5. 迁移从 `migrations/default/` 移到 `migrations/tenant/`，序号接在后面。
  6. 测试改用 `idb/idbtest`。
  `TenantRows`（共享库里按 `tenant_id` 列区分）的步骤同理，另加表结构和查询的改动。步骤以实际对照出来的为准。
- 第 12 章的端到端测试会照这一节的步骤逐条改生成的模块，所以每一步要写到“改哪个文件、把什么换成什么”的程度。
- `templates` 包的 `TestProfilesInSync`：`internal/infra/idb/` 只有 saas 有（已在 `only` 里）；saas 的 `config/config.yaml.tmpl`、两份 README、`AGENTS.md.tmpl`、`.env.example.tmpl` 已在“允许不同”的名单上。
- 这一章和第 9 章同时做：第 9 章改 `templates/profiles/hello` 和生成器，互不相干。
- 约定见仓库根目录 `AGENTS.md`：注释中文，字符串英文；包文档只写在 `doc.go`。

## 步骤

- [x] 10.1 `idb/idbtest`：删掉五个连库文件，`idbtest.go` 改成调用 `internal/infra/idbtest` 的连库函数；对外的函数和行为不变，saas 模块的测试不用改。
- [x] 10.2 重写 `idb/doc.go` 的“把模块改成分租户”：先说明生成的模块在共享库（`database.default`），再分别给出改成 `TenantDBs`、`TenantRows` 的步骤。写完照着步骤在临时目录里做一遍验证（生成 saas 项目、`module new`、手工改、`go build`、`go test`；临时目录用完删掉）。
- [x] 10.3 包文档其余部分、`db.go`、`tenant.go` 的注释里，“生成的模块用 `NoTenant`”之类过时的说法改掉。`NoTenant` 这个值如果没有任何地方用了，在完成说明里提出来，由用户决定删不删，这一章不删。
- [x] 10.4 `config/config.yaml.tmpl` 的注释、两份 README、`AGENTS.md.tmpl`、`.env.example.tmpl`：共享库叫 `database.default`、迁移在 `migrations/default/`；租户库 `database.tenant`、迁移在 `migrations/tenant/`；`module new` 生成的模块落在共享库，要分租户看 `go doc ./internal/infra/idb`。

## 不要做

- 不要改 saas 的模块代码和它们的测试。
- 不要改 `templates/profiles/saas/internal/infra/idbtest`（公共的那份）和 `docs/agent/`。
- 不要改 `templates/profiles_test.go`；对照测试因为 saas 的某个文件失败时，说明那个文件本该和别处一样，改回一样。
- 不要改别的 profile、生成器、教程。
- 不要删 `TenantRows`。
- 不要提交、不要推送。

## 怎么算做完

- 四种数据库标签下 saas 都能编译，说明连库改成复用后没有漏。
- `idb/idbtest` 里只剩一两个文件。
- 包文档里的步骤提到 `MustDefault`，也就是从新的生成结果讲起。
- `go test ./templates/ ./templates/profiles/saas/...`：saas 的测试和对照测试通过。
