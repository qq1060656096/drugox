---
id: ch09
title: hello 照早期重写，生成器支持没有数据库的 profile
part: 4
depends_on: []
status: done
touches:
  - templates/profiles/hello/**
  - templates/profiles_test.go
  - templates/layout_test.go
  - templates/embed.go
  - templates/README.md
  - cmd/drugox/internal/cli/*.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
verify:
  - test -z "$(gofmt -l templates cmd)"
  - go build ./...
  - go vet ./...
  - go vet -tags e2e ./cmd/...
  - test -f templates/profiles/hello/internal/module/hello/module.go
  - test ! -e templates/profiles/hello/migrations
  - test -z "$(grep -rli 'database\|数据库' templates/profiles/hello/config templates/profiles/hello/cmd templates/profiles/hello/internal)"
  - go test -count=1 ./templates/... ./cmd/drugox/internal/cli/ ./docs/
  - go run ./cmd/drugox profile list
---

## 目标

新增 profile `hello`，照早期的样子：只有 HTTP、配置、日志、多语言，带一个 `hello` 模块，`GET /hello?name=World` 返回翻译成当前语言的问候（`{"message":"Hi, World!"}`，中文是“你好，World！”）。没有数据库、缓存、队列，没有迁移目录、`docker-compose.yml`。生成后 `cp .env.example .env && make run` 就能访问。

生成器支持这种没有数据库的 profile：`hello` 不接受 `--db`、`--cache`、`--queue`、`--commands`、`--no-commands`；在 `hello` 项目里执行 `module new`、`migrate new` 时拒绝并说明原因。默认的 profile 仍是 `empty`。

## 背景

- 早期的 `hello` 在提交 `c00cb45` 之前的 `profiles/hello/`，20 个文件，用 `git show 'c00cb45^':profiles/hello/<路径>` 看，`git ls-tree -r --name-only 'c00cb45^' profiles/hello` 列清单：
  `.air.toml`、`.dockerignore`、`.env.example`、`.gitignore`、`AGENTS.md`、`CLAUDE.md`、`Dockerfile`、`Makefile`、`README.md`、`README.en.md`、`cmd/app/main.go`、`cmd/app/main_test.go`、`config/config.yaml`、`go.mod.tmpl`、`internal/module/hello/{handler.go,handler_test.go,module.go,translations/zh-CN.toml}`、`profile.yaml`、`runtime/.gitkeep`。
  早期的 `profile.yaml` 不要了（profile 的信息现在记在生成器里）。
- 它是参考，不是照抄：那之后框架和约定有变化。以现在的 `templates/profiles/empty/` 为准对照同名文件的写法（`cmd/app/main.go` 的 `app.Main`、自带命令的写法、`Makefile.tmpl`、`Dockerfile.tmpl`、`.tmpl` 后缀和占位词、两份 README 的结构、`AGENTS.md.tmpl`），再去掉数据库、缓存、队列、迁移相关的内容。
- 现在的 profile 机制：
  - `templates/profiles/<名字>/` 是完整项目，导入路径前缀 `github.com/qq1060656096/drugox/templates/profiles/<名字>`，占位词 `drugox-project`、`drugox_project` 生成时换成项目名和库名；以 `.tmpl` 结尾的文件用 `text/template` 渲染，字段见 `cmd/drugox/internal/cli/new.go` 的 `projectData`。生成规则在 `templates/doc.go` 的包文档。
  - `cmd/drugox/internal/cli/profile.go`：`profiles`（名字、模块、`NeedsQueue`、默认的 `Cache`、`Queue`）、`defaultProfile`、`title()`、`covers()`、`defaults()`、`resolveStack`（把 `--db`、`--cache`、`--queue` 和 profile 的默认值合成 `stack`，`DB` 为空时取 `sqlite`）。
  - `stack.go`：`stack{DB, Cache, Queue, Profile}`、`validate`、`marshal`（写 `.drugox.yaml`）、`loadStack`（`module new`、`migrate new` 读它；现有一条规则：有 `profile` 而没有 `db` 时认为是 v0.3.0 及更早生成的项目）。
  - `builtins.go` 的 `resolveCommands`：profile 带模块时不能配 `--commands`、`--no-commands`。`hello` 带模块，所以这条规则已经会拒绝，确认错误信息说得通。
  - `new.go` 的 `generateProject`：遍历 profile 的文件，再处理 `migrations/<分组>/`、`go.mod.tmpl`、`.drugox.yaml`。`hello` 没有 `migrations/`，要能处理。
- 应用没有 `database` 配置时能启动：`app/new.go` 里 `len(s.database) > 0` 才建库。
- 测试的例外：
  - `templates/profiles_test.go`：`allProfiles` 加 `hello`；`TestProfilesInSync` 要求模块和迁移以外的文件每个 profile 都有、同路径一字不差。`hello` 缺很多文件（迁移、`docker/`、`docker-compose.yml.tmpl`、`internal/infra/idbtest`、`docs/agent/`），有的文件内容也不同（配置、`Makefile.tmpl`、`.env.example.tmpl`、`go.mod.tmpl`、README、`AGENTS.md.tmpl`）。用 `different`、`only` 表达（键可以是以 `/` 结尾的目录），能和别处一样的文件（`.gitignore`、`.air.toml`、`.dockerignore`、`runtime/.gitkeep` 等）保持一样。
  - `templates/layout_test.go` 的 `TestModuleLayout` 要求示例模块和样板 `product` 一样分 `entry`、`service`、`biz`、`data`。`hello` 模块只有 `module.go`、`handler.go`，把它列为例外。
  - `TestProfilesHaveNoBusinessConditions`：模板里不能有 profile 的条件。`hello` 的模板里也不需要数据库、缓存、队列的条件，它是固定的。
- 命令行文字用 `mlang.T`（英文字符串字面量），改了以后执行 `go generate ./cmd/drugox/internal/cli`，补 `translations/zh-CN.toml`；错误信息小写开头、不带句号。约定见仓库根目录 `AGENTS.md`：注释中文，字符串英文，导出的标识符都要有以名字开头的注释。

## 步骤

- [x] 9.1 生成器：`profile` 加一个表示“没有数据库、缓存、队列”的字段，`profiles` 里加 `hello`（模块 `hello`）。`resolveStack`：这种 profile 写了 `--db`、`--cache`、`--queue` 时报错，错误里说它没有这些东西、要用可以选 `--profile empty`；`stack` 里三项记成 `none`。`dbChoices` 不要加 `none`，别的 profile 不能选没有数据库。
- [x] 9.2 `.drugox.yaml`：`hello` 项目写 `profile: hello`、`db: none`。`loadStack` 遇到 `db: none` 时，`module new`、`migrate new` 返回清楚的错误（这个项目没有数据库，生成的模块要数据库；用 `drugox new --profile empty` 或别的 profile 生成项目），不要被当成“v0.3.0 及更早的项目”。
- [x] 9.3 `new.go`：`generateProject`、`previewProject` 在没有 `migrations/` 时照常工作；生成后打印的下一步提示对 `hello` 说得通（没有 `make init`、迁移）。`profile.go` 的 `title()`、`covers()`、`defaults()` 给 `hello` 写说明文字。
- [x] 9.4 写 `templates/profiles/hello/`：对照早期的 20 个文件和现在的 `empty`。`config/config.yaml.tmpl` 只有 `app`、`http`、`log`、`lang`；`Makefile.tmpl` 没有迁移、消费者、`init`、`module` 这些目标；`go.mod.tmpl` 不带数据库驱动；两份 README 写清楚它是什么、怎么跑、`curl` 的例子（英文和 `?lang=zh-CN`），以及“要加带数据库的业务模块，用 `--profile empty` 或其他 profile 生成项目”。
- [x] 9.5 `hello` 模块：`module.go`、`handler.go`、`handler_test.go`、`translations/zh-CN.toml`，照早期的写，按现在的 API 调整；`cmd/app/main.go` 注册它，`cmd/app/main_test.go` 照 `empty` 的写。
- [x] 9.6 `templates/embed.go` 如有 profile 的清单或文档跟着改；`templates/profiles_test.go`、`templates/layout_test.go` 加上 `hello` 和它的例外。
- [x] 9.7 单元测试（`cmd/drugox/internal/cli`）：生成 `hello` 的文件清单和内容；带 `--db`、`--cache`、`--queue`、`--commands` 各自报错；在 `hello` 项目里 `module new`、`migrate new` 报错；`profile list` 列出七个。执行 `go generate` 并补译文。
- [x] 9.8 `templates/README.md` 的 profile 表加一行 `hello`（全文到第 11 章再改）。

## 不要做

- 不要改 `templates/profiles/` 下别的 profile。
- 不要让 `hello` 接受能力参数，也不要给它的模板加数据库、缓存、队列的条件。
- 不要把默认 profile 改成 `hello`。
- 不要改 `cmd/drugox/e2e*_test.go`（第 12 章加 `hello` 的用例）、教程和 `docs/`（第 11 章）。
- 不要动 `app`、`mdb` 等框架包；如果框架在没有数据库时启动不了，停下来说明。
- 不要提交、不要推送。

## 怎么算做完

- `hello` 目录在，里面有 `hello` 模块，没有迁移目录，配置、入口、模块里搜不到数据库。
- `go test ./templates/...`：`hello` 自己的测试通过（`GET /hello` 的英文和中文），对照测试和布局测试通过。
- `go test ./cmd/drugox/internal/cli/`：新加的生成和报错用例通过，翻译完整。
- `go run ./cmd/drugox profile list` 列出七个 profile，默认是 `empty`。
