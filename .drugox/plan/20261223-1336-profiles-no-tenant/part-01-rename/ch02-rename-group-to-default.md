---
id: ch02
title: 分组 business 改叫 default
part: 1
depends_on: [ch01]
status: done
touches:
  - templates/profiles/**
  - templates/module/**
  - templates/doc.go
  - templates/embed.go
  - templates/README.md
  - cmd/drugox/internal/cli/*.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
  - cmd/drugox/e2e*_test.go
verify:
  - test -z "$(gofmt -l .)"
  - go build ./...
  - go vet ./...
  - go vet -tags e2e ./cmd/...
  - test -z "$(grep -rlE 'migrations/business|database\.business|"business"|^  business:|group business|分组.{0,4}business|business 分组|BusinessGroup' templates cmd/drugox)"
  - test -z "$(find templates -type d -name business)"
  - go test -count=1 ./templates/... ./cmd/drugox/internal/cli/ ./docs/
  - go vet -tags drugox_mysql ./templates/...
---

## 目标

共享业务库的数据库分组从 `business` 改叫 `default`：配置是 `database.default.default`，迁移在 `migrations/default/`。六个 profile（`empty`、`lite`、`queue`、`standard`、`standard-queue`、`saas`）和样板 `templates/module` 一起改。只改名字，不改行为；租户库分组 `tenant`、队列分组 `queue` 不动。

## 背景

- 依赖第 1 章：空项目的目录已经叫 `templates/profiles/empty`。
- 分组名现在写在这些地方：
  - `templates/doc.go` 的常量 `BusinessGroup = "business"`，`cmd/drugox/internal/cli/module_new.go`、`migrate.go` 用它。
  - 每个 profile 和样板的 `internal/infra/idb/doc.go`：`Group = "business"`；`idb/db.go`、`idb/idbtest/idbtest.go`、`idb_test.go` 的注释和用法。
  - 每个 profile 的 `config/config.yaml.tmpl`（`database:` 下的 `business:` 和上面的注释）、`.env.example.tmpl`、`AGENTS.md.tmpl`、`README.md.tmpl`、`README.en.md.tmpl`、`migrations/embed.go` 的注释。
  - 迁移目录 `migrations/business/`（`saas` 没有这个目录，它的迁移在 `migrations/tenant/`）。
  - 生成器的测试和端到端测试里写死的路径 `migrations/business`。
- mdb 约定 `default` 分组的 `default` 连接是单库用的：`mdb.Manager.Default()` 等于 `Conn("default", "default")`（`mdb/manager.go`）。这一章只改名，模块仍经过 `idb` 拿库，后面的章再改成 `MustDefault()`。
- 同一个路径的文件在各 profile 和样板里必须一字不差（`templates` 包的 `TestProfilesInSync`），所以公共文件要一起改成一样的。
- 约定见仓库根目录 `AGENTS.md`：注释中文，字符串英文。

## 步骤

- [x] 2.1 `templates/doc.go`：`BusinessGroup` 改名 `DefaultGroup`，值 `"default"`，注释跟着改；所有引用处改名。
- [x] 2.2 六个 profile 和样板里：`git mv migrations/business migrations/default`（有的才改）；`idb.Group = "default"`；配置里 `database.business` 改 `database.default`；注释、README、`AGENTS.md.tmpl`、`.env.example.tmpl` 里的 `business` 分组和 `migrations/business` 改成 `default`。“共享业务库”这个说法可以保留。
- [x] 2.3 `cmd/drugox/internal/cli`：`module_new.go`、`migrate.go`、`new.go`、`profile.go` 里的 `business`（常量引用、注释、说明文字）；说明文字改了就执行 `go generate ./cmd/drugox/internal/cli` 并补译文。
- [x] 2.4 `cmd/drugox/internal/cli/*_test.go`、`cmd/drugox/e2e*_test.go` 里的 `migrations/business`、`"business"` 改成 `default`。
- [x] 2.5 `templates/README.md`、`templates/embed.go`、`templates/doc.go` 包文档里的 `business` 改掉。
- [x] 2.6 注意区分：英文说明文字里当普通词用的 business（“business database”“business modules”“how the business works”）不是分组名，不要改。

## 不要做

- 不要动 `mdb`、`mmigrate`、`app`、`internal/mdbtest`、`internal/mqueuetest`：它们的文档和测试用 `business` 当多租户分组的例子，和这里无关。
- 不要动教程和 `docs/` 下的文档，第 11 章统一改。
- 不要去掉 `idb` 或租户的任何代码，后面的章做。
- 不要提交、不要推送。

## 怎么算做完

- `templates` 和 `cmd/drugox` 里不再把 `business` 当分组名用（路径、配置键、常量、带引号的字符串），也没有叫 `business` 的目录。英文里当普通词用的 business（如 “business database”“business modules”）保留。
- `go test ./templates/...`：对照测试通过，各 profile 的数据层测试在 `default` 分组上建表通过。
- `go test ./cmd/drugox/internal/cli/`：生成的项目配置是 `database.default`，`module new` 把迁移加进 `migrations/default/`。
- `go vet -tags drugox_mysql ./templates/...`：按数据库分的文件在别的标签下也能编译（另外三个标签改动相同，第 12 章全跑）。
