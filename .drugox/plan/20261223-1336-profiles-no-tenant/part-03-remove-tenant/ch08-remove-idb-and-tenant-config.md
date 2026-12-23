---
id: ch08
title: 删掉 idb 和租户配置，改项目文档
part: 3
depends_on: [ch06, ch07]
status: done
touches:
  - templates/profiles/empty/**
  - templates/profiles/lite/**
  - templates/profiles/queue/**
  - templates/profiles/standard/**
  - templates/profiles/standard-queue/**
  - templates/profiles/saas/docs/agent/**
  - templates/profiles/saas/migrations/embed.go
  - templates/module/migrations/embed.go
  - templates/profiles_test.go
  - cmd/drugox/internal/cli/new_test.go
  - cmd/drugox/internal/cli/profile_test.go
  - cmd/drugox/internal/cli/stack_test.go
  - cmd/drugox/internal/cli/module_new_test.go
verify:
  - test -z "$(gofmt -l templates cmd)"
  - go build ./...
  - go vet ./...
  - go vet -tags e2e ./cmd/...
  - test -z "$(ls -d templates/profiles/*/internal/infra/idb | grep -v /saas/)"
  - test -z "$(grep -rli 'tenan\|租户' templates/profiles/empty templates/profiles/lite templates/profiles/queue templates/profiles/standard templates/profiles/standard-queue)"
  - go test -count=1 ./templates/... ./cmd/drugox/internal/cli/ ./docs/
  - go vet -tags drugox_postgres ./templates/...
---

## 目标

`empty`、`lite`、`queue`、`standard`、`standard-queue` 五个 profile 里彻底没有多租户：没有 `internal/infra/idb`，配置里没有 `tenant:` 段和缓存 bin `tenant`，README、`AGENTS.md`、`docs/agent/` 不提租户。只有 `saas` 还带 `idb`。

## 背景

- 依赖第 6、7 章：这五个 profile 的模块都已经不导入 `internal/infra/idb`（`empty` 本来就没有模块）。样板 `templates/module` 在第 5 章已经没有 `idb`。
- 每个 profile 里还提到租户的非模块文件，以 `lite` 为例：
  - `internal/infra/idb/`（`db.go`、`tenant.go`、`doc.go`、`idb_test.go`、`idbtest/` 六个文件）。
  - `config/config.yaml.tmpl`：`tenant:` 段（`resolvers`、`required`、`header: x-tenant-id`）、`cache.bins` 里的 `tenant`、`database:` 上面的注释。
  - `README.md.tmpl`、`README.en.md.tmpl`、`AGENTS.md.tmpl`、`.env.example.tmpl`、`migrations/embed.go` 的注释。
  - `docs/agent/`：`module-crud.md.tmpl`、`module-cmd.md`、`module-job.md.tmpl`、`module-reference.md.tmpl`、`module-http.md.tmpl`、`module-queue.md.tmpl`。它们讲怎么照样板写模块，内容要和第 5 章改好的样板 `templates/module/internal/module/product` 一致（先读样板）。
  - 模块的 `translations/zh-CN.toml` 里如果还有租户的条目（第 6、7 章应已清掉）。
- `docs/agent/` 在六个 profile 里是同一份：在 `saas` 项目里 `module new` 生成的也是不分租户的模块，所以 `saas` 的 `docs/agent/` 一起改，保持一字不差。`saas` 的 `AGENTS.md.tmpl` 已经在“允许不同”的名单上，这一章不动它。
- `templates/profiles_test.go`：`different`（路径 → 允许和别处不同的 profile）、`only`（只有部分 profile 有的文件）；第 4 章起键可以是以 `/` 结尾的目录。规则：模块和迁移以外的文件每个 profile 都要有，除非写进 `only`；名单里过时的条目算失败。
- `cmd/drugox/internal/cli/new_test.go` 对生成结果的断言里有：`internal/infra/idb/*.go` 存在、配置里有 `\ntenant:\n`（原因写的是“每个项目都能识别租户，给手工分租户的模块用”）、缓存 bin `tenant`。这些对非 saas 的项目要反过来断言；saas 的用例保留。
- 应用没有 `tenant` 配置时照常启动；去掉后跑一下 `lite` 的测试确认。
- 约定见仓库根目录 `AGENTS.md`：注释中文，字符串英文。

## 步骤

- [x] 8.1 五个 profile 删掉 `internal/infra/idb/`（连同 `idb/idbtest/`）。
- [x] 8.2 五个 profile 的 `config/config.yaml.tmpl`：删 `tenant:` 段和缓存 bin `tenant`；`database:` 的注释改成：`default` 分组的 `default` 连接是业务库，模块用 `a.DB.MustDefault()`，迁移在 `migrations/default/`。`.env.example.tmpl` 的注释同样处理。`migrations/embed.go` 七处是同一份（六个 profile 加样板 `templates/module`），注释里租户库分组的说法只对 saas 成立：要么七处改成对谁都成立的同一句话，要么 saas 的单独一份并写进 `different`，选前一种。
- [x] 8.3 五个 profile 的 `README.md.tmpl`、`README.en.md.tmpl`、`AGENTS.md.tmpl`：删掉或改写提到租户、`idb` 的句子；提到测试连库的地方改成 `internal/infra/idbtest`。两种语言对应着改。
- [x] 8.4 六个 profile 的 `docs/agent/`：按新的样板改写，不提租户、`idb`、`Tenancy`；六份一字不差。
- [x] 8.5 `templates/profiles_test.go`：`only` 加 `"internal/infra/idb/": {"saas"}`；`different` 里按实际加上或去掉条目（如 `config/config.yaml.tmpl` 现在 saas 也不同于其余，`AGENTS.md.tmpl` 等）。
- [x] 8.6 `cmd/drugox/internal/cli` 的测试：`new_test.go` 里对 `idb` 文件、`tenant:` 段、缓存 bin `tenant` 的断言，非 saas 的改成“没有”，saas 的保留；`profile_test.go`、`stack_test.go`、`module_new_test.go` 里受影响的一并改。

## 不要做

- 不要改 `saas` 里 `docs/agent/` 以外的文件（第 10 章做）。
- 不要改模块的代码逻辑；发现模块里还有租户代码时，说明是第 6、7 章漏了，停下来说明。
- 不要改 `cmd/drugox/e2e*_test.go`（第 12 章）、教程和 `docs/`（第 11 章）。
- 不要改生成器的非测试代码。
- 不要提交、不要推送。

## 怎么算做完

- 只有 `saas` 有 `internal/infra/idb`。
- 五个 profile 的目录里搜不到“租户”和 `tenan`。
- `go test ./templates/...`：五个 profile 的测试在没有 `idb` 和 `tenant` 配置时通过，对照测试通过。
- `go test ./cmd/drugox/internal/cli/`：生成的非 saas 项目没有 `idb` 和租户配置，saas 的有。
- PostgreSQL 标签下能编译。
