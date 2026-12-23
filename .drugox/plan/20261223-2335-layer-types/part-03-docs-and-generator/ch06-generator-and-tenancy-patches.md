---
id: ch06
title: 生成器测试和租户补丁跟上样板
part: 3
depends_on: []
status: done
touches:
  - cmd/drugox/internal/cli/**
  - cmd/drugox/*_test.go
  - templates/profiles/saas/internal/infra/idb/doc.go
verify:
  - 'test -z "$(gofmt -l cmd templates/profiles/saas/internal/infra)"'
  - 'go vet ./cmd/... ./templates/profiles/saas/...'
  - 'go vet -tags e2e ./cmd/drugox/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
  - 'test -z "$(grep -rnE "[A-Za-z]+(Request|Reply)\b" cmd templates/profiles/saas/internal/infra --include="*.go" | grep -vE "http\.Request|NewRequest|BadRequest")"'
  - 'go test -tags e2e -count=1 -timeout 30m -run "TestE2EBusiness|TestE2EQueueAndJob|TestE2ESaaS" ./cmd/drugox/'
---

## 目标

样板 `product` 改了写法之后，跟着它走的三样东西都对得上：生成器的测试、`saas` 里“把模块改成分租户”的逐步补丁、端到端测试里同样的补丁。`drugox module new` 各种参数生成的模块都能编译、测试通过。

## 背景

- 第 1 章已经把 `templates/module/internal/module/product/` 改成：`service` 收 `XxxInput`、返回 `XxxOutput`（按 ID 的方法直接收 `id`，没有参数的只收 `ctx`），`biz` 的 usecase 收 `XxxParams`、工厂 `NewProduct`，校验在 `biz`。先读一遍改完的样板。
- 生成器（`cmd/drugox/internal/cli/module_new.go`）把样板里的 `Product`、`product` 换成新模块的名字（小驼峰的规则：样板名后面紧跟大写字母时，如 `productRepo` → `orderItemRepo`），再按功能标记 `//drugox:if crud|queue|job` 留下或删掉代码段。
  - `module_new.go` 第 807 行附近的注释提到“样板 service 包的 defaultSize 和 ListXxxRequest 的校验”，默认值和校验现在在 `biz`。
  - `module_new_test.go` 第 111 行断言生成的 `service/order_item.go` 里有 `func (s *OrderItemService) ListOrderItem(ctx context.Context, req *ListOrderItemRequest…`。
- `templates/profiles/saas/internal/infra/idb/doc.go` 的包文档里有一套逐步的补丁（“把模块改成分租户”），每一步写明把样板的哪一段原文换成什么。`cmd/drugox/e2e_tenancy_test.go` 用 `moduleEditor`（`edit`、`editN`、`editAll`、`through`、`upTo`）按同样的原文在生成的模块上打同样的补丁，再编译、跑测试。两处必须和样板的原文一致，原文对不上时端到端测试会报找不到要替换的文字。
  - 已知两处要改：`idb/doc.go` 第 193 行附近和 `e2e_tenancy_test.go` 第 316 行附近的 `svc.PurgeInactiveProducts(ctx, &service.PurgeInactiveProductsRequest{})`。
  - 其余的补丁对着 `data/product.go`、`data/data.go`、`module.go`、`entry` 里处理错误的函数，第 1 章尽量没动这些地方，但要逐条核对。
- 端到端测试用标签 `e2e`：`go test -tags e2e ./cmd/drugox/`，在临时目录里生成项目再编译、跑测试，全量大约 5 分钟。
- 如果改了 `cmd/drugox/internal/cli` 里显示给用户的文字，要在这个包里执行 `go generate` 并补 `translations/zh-CN.toml`（见仓库 `AGENTS.md`“命令行的界面文字”）。这一章预计不用改这类文字。

## 步骤

- [x] 6.1 `module_new_test.go`：第 111 行的断言改成新签名；补几条断言，确认改名对新名字也对（如 `OrderItemOutput`、`CreateOrderItemParams`、`func NewOrderItem(`、`toOrderItemOutput`）。
- [x] 6.2 `module_new.go`：改第 807 行附近的注释；通读一遍生成器里依赖样板原文的地方（按字符串匹配、插入代码的），对不上的改掉。
- [x] 6.3 `idb/doc.go`：把每一步引用的原文和改完的样板逐条对照，改掉对不上的；补丁之后的代码也按新约定写。
- [x] 6.4 `e2e_tenancy_test.go`：和 6.3 一一对应地改。
- [x] 6.5 其余端到端测试（`e2e_test.go`、`e2e_business_test.go`、`e2e_examples_test.go`）：查有没有手写模块代码或依赖旧类型名的地方；HTTP 的请求和断言不该需要改，要改时先确认不是前面几章改坏了接口。

## 不要做

- 不改样板和示例模块的代码：发现它们有问题时停下来报告，不在这一章里顺手改。
- 不改端到端测试对 HTTP 状态码、JSON、命令行输出的断言来“让测试通过”。
- 不改 `idb` 包的 Go 代码，只改 `doc.go` 的包文档。
- 不改文档（第 5 章做）。

## 怎么算做完

- 前三条：格式、`go vet`（含 `e2e` 标签）通过。
- 第四条：生成器的单元测试通过。
- 第五条：这些文件里没有 `XxxRequest`、`XxxReply`。
- 第六条：三组端到端测试通过，它们会用各种参数生成模块、按租户补丁改模块、生成 `saas` 项目，再编译和跑测试。
