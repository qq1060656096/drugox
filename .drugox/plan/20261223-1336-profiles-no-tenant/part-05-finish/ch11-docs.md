---
id: ch11
title: 文档跟上七个 profile 和不分租户的写法
part: 5
depends_on: []
status: done
touches:
  - README.md
  - README.en.md
  - AGENTS.md
  - docs/**/*.md
  - cmd/drugox/README.md
  - templates/README.md
  - templates/doc.go
  - cmd/drugox/internal/cli/cli.go
  - cmd/drugox/main.go
verify:
  - test -z "$(gofmt -l templates cmd)"
  - go vet ./templates/ ./cmd/...
  - go test -count=1 ./docs/ ./templates/
  - test -z "$(grep -rn --exclude=upgrade.md 'migrations/business\|database\.business' README.md README.en.md AGENTS.md docs cmd/drugox/README.md templates/README.md templates/doc.go)"
  - test -z "$(grep -rln '六种项目\|the six projects' README.md README.en.md docs cmd/drugox/README.md templates/README.md)"
  - grep -q 'empty' docs/tutorial/README.md
  - grep -q 'empty' docs/guides/upgrade.md
---

## 目标

文档和现在的代码一致：七个 profile（`hello`、`empty`、`lite`、`queue`、`standard`、`standard-queue`、`saas`），默认是 `empty`；只有 `saas` 有多租户和 `internal/infra/idb`；其余的项目用 `database.default.default`、`migrations/default/`、`a.DB.MustDefault()`。中英文两份一一对应。

## 背景

- 这一章之前代码已经改完，以代码为准写文档。先看：
  - `go run ./cmd/drugox profile list`：七个 profile 和各自的说明。
  - `templates/profiles/<名字>/README.md.tmpl`：每个 profile 生成的 README。
  - `templates/profiles/saas/internal/infra/idb/doc.go` 的“把模块改成分租户”一节：手工分租户的新步骤。
  - `templates/module/internal/module/product/`：`module new` 的样板现在的写法。
- 这次改动的要点：
  - 现在叫 `empty` 的是没有模块、带数据库的空项目，不写 `--profile` 时用它（以前叫 `hello`）。
  - 新的 `hello` 只有 HTTP、配置、日志、多语言和一个 `hello` 模块；不接受 `--db`、`--cache`、`--queue`、`--commands`；在它的项目里不能 `module new`。
  - 分组 `business` 改叫 `default`：`database.default`、`migrations/default/`。
  - 非 saas 的项目和 `module new` 生成的模块不经过 `idb`，没有 `Tenancy`、`--tenant-id`、配置里的 `tenant:` 段；测试连库用 `internal/infra/idbtest`。
  - saas：共享库 `database.default`，租户库 `database.tenant`；生成的模块落在共享库，手工分租户要照 `book` 模块改几处，不再是改一个常量。
- 文档的规矩在仓库根目录 `AGENTS.md` 的“文档”一节：
  - 一件事只在一个地方写全，别处写一句话再链接。示例的运行步骤只写在 profile 的 `README.md.tmpl` 里，教程不抄。
  - 只有根目录 `README.md` 和 `docs/tutorial/` 有英文版 `<名字>.en.md`，改一份同步改另一份，标题层级一一对应。
  - `docs/README.md` 和根目录 `README.md` 内容一样，只是链接按各自的位置写；改一份同步改另一份和 `README.en.md`。
  - `go test ./docs/` 检查所有相对链接、锚点和中英文对应。
- 要改的地方（用 `git ls-files | xargs grep -n` 找，不要漏英文版）：
  - `docs/tutorial/01-run`、`02-module`、`03-queue`、`04-transactions`、`05-outbox`、`06-multitenancy`（各有 `.en.md`）：`migrations/business`、`internal/infra/idb`、`Tenancy`、`--tenant-id` 在非 saas 章节里的说法。
  - `docs/tutorial/06-multitenancy` 第 7 步“给自己的模块分租户”：现在写的是改一个常量，改成新的步骤概述并指向 `go doc ./internal/infra/idb`；表里 `idb.TenantRows`、`idb.TenantDBs` 两行的“要改什么”跟着改。
  - `docs/tutorial/README`（和 `.en`）的章节表：第 8 章用的 profile 写 `empty`。`08-existing-kafka` 的命令不用变（不写 `--profile` 就是 `empty`），提到“空项目”的地方说明它叫 `empty`。
  - 根 `README.md`、`README.en.md`、`docs/README.md`：“六种项目”改成七种，说明 `hello` 和 `empty` 各是什么。
  - `cmd/drugox/README.md`：“创建项目”的 profile 表加 `empty`、改 `hello`；`--commands` 只能配 `empty`；`module new` 的说明里关于 `idb` 和分组的话；`hello` 项目里不能 `module new`。
  - `templates/README.md`：profile 表七行、“公共文件一起改”里 `idb` 的例子、“模块样板”表里 `module/internal/infra/idb` 那行（现在是 `idbtest`）、生成规则。
  - `templates/doc.go` 的包文档：profile 的清单、`BusinessGroup` 的说法、“租户”一节。
  - `AGENTS.md`：“profile 和模块样板”一节里公共文件的例子（`internal/infra/idb` 换成 `internal/infra/idbtest`）、包名前缀那条的例子（`idb` 现在只有 saas 有）。
  - `docs/architecture.md`、`docs/guides/deploy.md`、`docs/guides/troubleshooting.md` 里提到分组、`idb`、空项目的地方。
  - `cmd/drugox/internal/cli/cli.go`、`cmd/drugox/main.go` 的包文档里如果列了 profile。
- `docs/guides/upgrade.md` 的“改名对照”表里已经有一行讲 `--example` 改成 `--profile`、`plus` 改名 `standard-queue`。

## 步骤

- [x] 11.1 教程第 1 到 6 章和目录页，中英文一起改。
- [x] 11.2 根 README 三份、`cmd/drugox/README.md`。
- [x] 11.3 `templates/README.md`、`templates/doc.go` 的包文档、`AGENTS.md`、`docs/architecture.md`、`docs/guides/` 下其余几篇。
- [x] 11.4 `docs/guides/upgrade.md` 加改名说明：空项目的 profile 从 `hello` 改叫 `empty`（`.drugox.yaml` 里的 `profile: hello` 改成 `profile: empty`），`hello` 现在是另一个东西；分组 `business` 改叫 `default`（配置的 `database.business`、目录 `migrations/business/`，已经执行过的迁移记录里的分组名要一并处理，先确认 `mmigrate` 怎么记分组再写）；`internal/infra/idb` 只有 `--profile saas` 的项目有，老项目可以留着不动。
- [x] 11.5 全文搜一遍 `business`、`idb`、`六`、`six`、`hello`，逐处确认说法和代码一致。

## 不要做

- 不要改代码的行为；`templates/doc.go`、`cli.go`、`main.go` 只改注释。
- 不要改 `templates/profiles/` 下的文件（各 profile 的 README 模板前面的章已改）。
- 不要改 `mdb`、`mmigrate` 等包的 README：它们用 `business` 举多租户的例子，和这里无关。
- 不要把示例的运行步骤抄进教程。
- 不要提交、不要推送。

## 怎么算做完

- `go test ./docs/`：链接、锚点、中英文对应都通过。
- 文档里没有 `migrations/business`、`database.business`（升级指南的改名说明除外），没有“六种项目”“the six projects”。
- 教程目录页和升级指南里有 `empty`。
