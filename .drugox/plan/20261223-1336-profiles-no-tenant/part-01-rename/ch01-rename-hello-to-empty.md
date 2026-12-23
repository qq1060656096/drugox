---
id: ch01
title: 空项目 hello 改名 empty 并设为默认
part: 1
depends_on: []
status: done
touches:
  - templates/profiles/hello/**
  - templates/profiles/empty/**
  - templates/profiles_test.go
  - templates/layout_test.go
  - templates/README.md
  - templates/doc.go
  - cmd/drugox/internal/cli/*.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
  - cmd/drugox/main.go
  - cmd/drugox/e2e*_test.go
verify:
  - test -z "$(gofmt -l .)"
  - go build ./...
  - go vet ./...
  - go vet -tags e2e ./cmd/...
  - test ! -e templates/profiles/hello
  - go test -count=1 ./templates/... ./cmd/drugox/internal/cli/ ./docs/
---

## 目标

现在叫 `hello` 的 profile（没有模块、带数据库的空项目）改名 `empty`，仍是不写 `--profile` 时的默认。生成结果除了名字以外不变。做完后暂时没有叫 `hello` 的 profile，第 9 章会照早期的样子新写一个。

## 背景

- drugox 是 Go 框架加脚手架命令行。`templates/profiles/<名字>/` 每个目录是一份完整的项目，`drugox new --profile <名字>` 整个复制；每个目录在本仓库里能编译、能测试，导入路径前缀是 `github.com/qq1060656096/drugox/templates/profiles/<名字>`。
- profile 的名字还记在 `cmd/drugox/internal/cli/profile.go`：`defaultProfile`、`profiles`、`title()`、`covers()`、`defaults()`，以及 `new.go`、`builtins.go` 里的说明文字。
- `templates/profiles_test.go` 的 `allProfiles` 要和目录一一对应；`different`、`only` 里按 profile 名列例外。
- 开发约定在仓库根目录的 `AGENTS.md`：注释用中文，代码里的字符串用英文；命令行文字用 `mlang.T`，改了以后在 `cmd/drugox/internal/cli` 里执行 `go generate`，再把 `translations/zh-CN.toml` 里新增的空值填上译文。

## 步骤

- [x] 1.1 `git mv templates/profiles/hello templates/profiles/empty`，把目录里所有文件中的 `templates/profiles/hello` 换成 `templates/profiles/empty`。
- [x] 1.2 `empty/README.md.tmpl`、`README.en.md.tmpl` 里写的 profile 名 `hello` 改成 `empty`。
- [x] 1.3 `profile.go`：`defaultProfile = "empty"`，各个 `switch` 里的名字跟着改；`new.go`、`builtins.go`、`cli.go`、`cmd/drugox/main.go` 里提到 `hello` 的说明文字和注释改成 `empty`。
- [x] 1.4 在 `cmd/drugox/internal/cli` 里执行 `go generate ./cmd/drugox/internal/cli`，填上 `translations/zh-CN.toml` 里新增的空值，删掉过时的条目由它自己处理。
- [x] 1.5 `templates/profiles_test.go` 的 `allProfiles` 和名单里的 `hello` 改成 `empty`（保持字母顺序）；`templates/layout_test.go` 里如有 profile 名也改。
- [x] 1.6 `cmd/drugox/internal/cli/*_test.go`、`cmd/drugox/e2e*_test.go` 里写死的 `hello` 改成 `empty`。
- [x] 1.7 `templates/README.md` 的表里链接到 `profiles/hello/` 的那一行改成 `empty`（只为不断链，全文到第 11 章再改）；`templates/doc.go` 包文档里的 `hello` 改成 `empty`。

## 不要做

- 不要改生成出来的项目的任何行为，这一章只是改名。
- 不要新建 `templates/profiles/hello`，那是第 9 章的事。
- 不要改教程、根目录 README、`cmd/drugox/README.md`，第 11 章统一改。
- 不要提交、不要推送。

## 怎么算做完

- `gofmt`、`go build`、`go vet`（含 `e2e` 标签）没有输出。
- `templates/profiles/hello` 不存在。
- `go test ./templates/...`：对照测试认可 `empty` 这个目录，各 profile 自己的测试通过。
- `go test ./cmd/drugox/internal/cli/`：`TestTranslationsComplete` 说明翻译没有漏。
- `go test ./docs/`：没有断掉的链接。
