---
id: ch07
title: 全量验证和收口
part: 4
depends_on: []
status: done
touches:
  - templates/profiles_test.go
  - templates/layout_test.go
verify:
  - 'test -z "$(gofmt -l .)"'
  - 'go vet ./...'
  - 'go vet -tags integration ./...'
  - 'go vet -tags e2e ./cmd/drugox/'
  - 'go test -count=1 ./...'
  - 'go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/'
  - 'test -z "$(grep -rnE "[A-Za-z]+(Request|Reply)\b" templates cmd --include="*.go" | grep -vE "http\.Request|NewRequest|BadRequest")"'
  - 'test -z "$(grep -rnE --exclude=upgrade.md "[A-Za-z]+(Request|Reply)\b" --include="*.md" --include="*.tmpl" docs templates cmd README.md README.en.md AGENTS.md | grep -vE "http\.Request|BadRequest")"'
  - 'test -z "$(grep -n "mvalid.Validate" templates/module/internal/module/*/service/*.go templates/profiles/*/internal/module/*/service/*.go | grep -vE "/event\.go:|/bookimport/|_test\.go:|Validate\(ctx, ev\)")"'
---

## 目标

前六章做完后，整个仓库的检查全部通过，对照测试的名单和实际一致，没有漏改的旧名字。

## 背景

- 这次改的是模块三层的类型约定：`service` 收 `XxxInput`、返回 `XxxOutput`；`biz` 的 usecase 收 `XxxParams`、返回业务对象，工厂 `NewXxx` 负责整理、校验、默认值和初值；`data` 收业务对象、返回业务对象，表的行 `record` 私有。涉及样板 `templates/module/internal/module/product`、各 profile 的 `book`、`lending`、`notice`、`queue` 的 `bookimport`、生成器测试、`saas` 的 `idb/doc.go`、文档。`hello` 模块不分层，不在范围里。
- `templates/profiles_test.go`：`different`（路径 → 和别处不同的 profile）、`only`（路径 → 有它的 profile）。`TestProfilesInSync` 对名单里过时的条目也报失败。前面几章没有改这个文件，如果有文件因为这次改动变得相同或不同，在这里更新名单和旁边的注释。
- `templates/layout_test.go` 的 `TestModuleLayout` 检查模块的文件组织（`XxxUsecase`、`NewXxxRepo`、`XxxService` 在哪个文件），这次不该需要改；它失败时先看是不是某一章把声明挪了地方。
- 仓库根目录的 `build/` 是被忽略的构建产物，不属于这次改动，不改、不删。

## 步骤

- [x] 7.1 在仓库根目录依次跑 `verify` 里的命令，记下每条的结果。
- [x] 7.2 `TestProfilesInSync` 报名单过时或文件不一致时：是名单的问题就改 `templates/profiles_test.go`；是某个 profile 漏抄了就记下来。
- [x] 7.3 搜漏网的旧写法：`service` 里的 `mvalid.Validate`（对消息的校验和 `bookimport` 的批次大小除外）、测试里手写业务对象交给 `Save`、注释里的“请求类型”“返回类型”等说法。
- [x] 7.4 生成一个项目看一眼：`go run ./cmd/drugox new demo --profile standard-queue --replace "$PWD" --no-tidy`（在临时目录里），再在里面 `module new order_item --with-queue --with-job`，确认生成的 `service`、`biz` 的类型名和约定一致。
- [x] 7.5 写报告：每条命令的结果、改了名单的哪几条、发现但不属于本章文件的问题（哪一章、哪个文件、什么现象）。

## 不要做

- 本章只改 `touches` 里的两个文件。别的文件有问题时写进报告，由发起人决定怎么修，不在这里改。
- 不为了让检查通过而放宽 `verify`、往 `different` 里加本该一样的文件，或者删测试。
- 不改、不删 `build/`。

## 怎么算做完

- 前四条：格式和各种标签下的 `go vet` 通过。
- 第五、六条：全部单元测试和全量端到端测试通过。
- 第七、八条：代码和文档里都没有 `XxxRequest`、`XxxReply`。
- 第九条：`service` 里没有校验。三处例外：样板的 `service/event.go` 和 `notice` 里对消息的校验（`mvalid.Validate(ctx, ev)`），以及没有 `biz` 的 `bookimport` 对批次大小的校验。
