---
id: ch12
title: 端到端测试、名单收紧、全量验证
part: 5
depends_on: [ch11]
status: done
touches:
  - cmd/drugox/e2e*_test.go
  - templates/profiles_test.go
  - templates/profiles/saas/internal/infra/idb/doc.go
verify:
  - test -z "$(gofmt -l .)"
  - go vet ./...
  - go vet -tags e2e ./cmd/...
  - go vet -tags integration ./...
  - test -z "$(grep -n 'ch12' templates/profiles_test.go)"
  - go test -count=1 ./...
  - go test -count=1 -tags drugox_mysql ./templates/...
  - go test -count=1 -tags drugox_postgres ./templates/...
  - go test -count=1 -tags drugox_sqlserver ./templates/...
  - go test -count=1 -tags drugox_oracle ./templates/...
  - go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/
---

## 目标

端到端测试跟上新的生成结果并全部通过；对照测试里 saas 的模块从“整目录允许不同”收紧成按文件列名单；所有检查跑一遍，确认这次调整完整落地。

## 背景

- 这次调整的结果（前面各章已做完）：
  - 七个 profile：`hello`（只有 HTTP 和一个 `hello` 模块，没有数据库）、`empty`（没有模块、带数据库，默认）、`lite`、`queue`、`standard`、`standard-queue`、`saas`。
  - 共享业务库的分组叫 `default`：`database.default`、`migrations/default/`。
  - 只有 saas 有 `internal/infra/idb`、`--tenant-id`、配置里的 `tenant:` 段；别的项目和 `module new` 生成的模块直接用 `a.DB.MustDefault()`。
  - saas 项目里 `module new` 生成的模块在共享库；手工改成分租户的步骤写在 `templates/profiles/saas/internal/infra/idb/doc.go` 的“把模块改成分租户”一节，教程 `docs/tutorial/06-multitenancy.md` 第 7 步有概述。
- 端到端测试在 `cmd/drugox/`，构建标签 `e2e`，约 5 分钟：
  - `e2e_test.go`：`newProject(t, 参数...)` 用编译出的 `drugox` 生成项目；`TestE2EMatrix` 生成多种组合并编译、测试。
  - `e2e_business_test.go`：`TestE2EBusiness`、`TestE2EQueueAndJob`。其中手工分租户的用例用 `tenantRowsByHand`、`tenantDBsByHand`，它们靠把 `const Tenancy = idb.NoTenant` 换成别的值，这个常量现在没有了；有的用例在不带 `--profile` 的项目（现在是 `empty`，没有 `idb`）里做 `TenantRows`，这已经做不了。还有断言日志里带 `x-tenant-id=b` 的地方，非 saas 的项目不再识别租户。
  - `e2e_examples_test.go`：每个图书 profile 一个用例，照生成项目 README 的“示例”一节跑；`TestE2ESaaS` 里也调了 `tenantDBsByHand`。
  - `e2e_commands_test.go`：`--commands`、`--no-commands`。
  - `e2e_tutorial_test.go`：`TestE2EExistingKafka` 直接取教程第 8 章的代码块编译运行。
- 对照测试 `templates/profiles_test.go`：第 4 章为了中途好改，把 saas 的 `internal/module/` 整个目录放进了 `different`，并留了 `TODO(ch12)`。用户确认过的结论是：最后按文件列名单，这样 saas 模块里和别处本该一样的文件（业务规则那几层 `biz`、`service` 等）仍然要求一字不差。
- 连数据库的测试在没设 `IDB_TEST_<数据库>_DSN` 时跳过，这是正常的；不要为了跑它们去启动或下载数据库镜像。
- 约定见仓库根目录 `AGENTS.md`：注释中文，测试名和断言说明用英文。

## 步骤

- [x] 12.1 先跑一遍端到端测试，记下失败的用例，逐个对照新的生成结果修：路径（`migrations/default`）、不再存在的文件和参数（非 saas 项目的 `idb`、`--tenant-id`、`x-tenant-id` 的日志字段）。
- [x] 12.2 手工分租户的用例：
  - 不带 `--profile`（`empty`）的项目里做 `TenantRows` 的用例删掉，或者移到 saas 项目里。
  - saas 项目里的 `tenantDBsByHand`（以及保留下来的 `tenantRowsByHand`）照 `idb/doc.go` 新的步骤重写，一步对应文档的一步；文档的步骤照着做不通时，回去改文档（`templates/profiles/saas/internal/infra/idb/doc.go`，这一处例外允许改），并在完成说明里写明。
- [x] 12.3 加 `hello` 的用例：生成、`go build`、`go test`、启动 `serve`，`GET /hello` 英文和 `?lang=zh-CN` 各一次；带 `--db mysql` 生成应失败；在项目里 `module new` 应失败。
- [x] 12.4 `TestE2EMatrix`、`e2e_commands_test.go` 里确认 `empty` 的组合都在（它们不写 `--profile`）。
- [x] 12.5 收紧名单：去掉 `"internal/module/": {"saas"}` 和 `TODO(ch12)`，换成 saas 模块里确实不同的文件逐个列出；saas 的模块如果比别处多或少文件，用 `only` 或单独的规则表达。列之前先看每个不同的文件：只是注释措辞不同、本该一样的，改成一样，不要列进名单。
- [ ] 12.6 全量验证：按 verify 的顺序跑。四种数据库标签的测试可以同时跑；端到端测试单独跑。
- [ ] 12.7 在完成说明里报告：名单最后有多少个文件；端到端测试删了、移了、加了哪些用例；有没有顺手发现前面各章漏掉的地方。

## 不要做

- 不要为了让测试通过去改 profile 或样板的行为；发现前面各章的问题时，小的（注释、漏改的一处名字）可以改并在完成说明里列出，大的停下来说明。
- 不要删掉 `TestProfilesInSync` 的规则或把更多目录整个放宽。
- 不要下载 Docker 镜像，不要启动外部服务。
- 不要提交、不要推送，不要打标签。

## 怎么算做完

- 格式和三种 `go vet` 没有输出。
- `templates/profiles_test.go` 里没有 `ch12` 的标记，saas 的模块按文件列在名单上。
- `go test ./...` 全部通过。
- 四种数据库标签下 `./templates/...` 通过。
- 端到端测试全部通过。
