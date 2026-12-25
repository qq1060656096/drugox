---
id: ch06
title: 端到端测试：加了资源的项目能编译、测试、运行
part: 3
depends_on: []
status: done
touches:
  - cmd/drugox/e2e_resource_test.go
verify:
  - 'test -z "$(gofmt -l cmd/drugox)"'
  - 'go vet -tags e2e ./cmd/drugox/'
  - 'go test -tags e2e -count=1 -timeout 30m -run "TestE2EResourceAdd" ./cmd/drugox/'
---

## 目标

有一个端到端测试 `TestE2EResourceAdd`：真的生成项目、用 `drugox module resource add` 加资源，然后编译、跑项目自己的测试、执行迁移、用命令行和 HTTP 走一遍新资源和原有资源。生成器的单元测试不编译项目，“加进去的代码能不能用”只有这里能证明。

## 背景

- 前两篇做好了命令 `drugox module resource add <模块> <资源>`：给已有的模块加一张表的增删改查，如 `drugox module resource add order order_item` 在 `internal/module/order/` 里加 `order_item` 的四层代码和测试、一个迁移（文件名里的模块段是 `order`），并在 `module.go` 里接上。新资源的命令是并列的 `order_item create|get|list`，路由是 `/order_items`。它和已有代码重名的名字带资源名（如 `biz.ErrOrderItemNotFound`），所以两个资源“不存在”的提示各是各的。
- 第 3 章改了 `drugox module consumer add`：模块有几个 service 变量时，用和模块同名的那个，自动注册消费组，输出里不再有 `by hand`。
- 端到端测试的写法看 `cmd/drugox/e2e_test.go` 和 `e2e_business_test.go`，文件开头都有 `//go:build e2e`：
  - `newProject(t, 参数...)` 生成项目，返回 `*project`；`p.moduleNew(名字, 参数...)` 执行 `go tool drugox module new`；`run(t, p.dir, "go", "tool", "drugox", ...)` 执行别的 drugox 命令并返回输出，`runIn` 返回错误不让测试失败。
  - `p.check()` 是 `go build`、`go vet`、`go test ./...`；`p.init()` 是 `make init`；`p.build()` 编译应用；`p.app(参数...)` 执行应用的命令，`p.appFails` 期望它失败；`p.serve()` 起服务，返回带 `url` 的 `server`；`p.read`、`p.write`、`p.files`。
  - `expect(t, 状态码, 方法, 地址, 请求体)` 发请求并返回响应体，`decode[T]` 解码；`e2e_business_test.go` 的 `product` 类型和 `list[T]` 可以直接用（样板的字段是 `name`、`description`、`status`）。
  - 子测试都 `t.Parallel()`。
- 2026-12-25 手工试过这两个场景（当时 `module.go` 是手工改的），结果可以当预期：`order_item create --name line1` 打印 `"id": 1` 的 JSON；`route list` 里 `/orders`、`/order_items` 各五条，都属于模块 `order`；迁移 `000002_<日期>_create_order_items.order.sqlite.sql` 由 `make init` 执行。

## 步骤

- [x] 6.1 读 `e2e_test.go`、`e2e_business_test.go` 的 `TestE2EBusiness` 和 `TestE2EQueueAndJob`。
- [x] 6.2 新建 `cmd/drugox/e2e_resource_test.go`，写 `TestE2EResourceAdd`，子测试名用英文：
  - **`generated module`**：`newProject(t, "--queue", "database")`，`p.moduleNew("order")`。
    - 在 `internal/module/order/service/order.go` 末尾加一段手写的代码（写法见 `addProductAndOrderItem`），之后检查它还在。
    - 执行 `go tool drugox module resource add order order_item`：输出里有 `Added resource order_item to module order`，没有 `by hand`；`migrations/default` 有两个文件，第二个的文件名里是 `.order.`；`cmd/app/main.go` 没变。
    - 再加一个 `order_refund`，同样没有 `by hand`。
    - 重复加 `order_item` 失败（`runIn` 返回错误），项目的文件没变（比较几个关键文件即可）。
    - `p.check()`、`p.init()`、再 `p.init()`（可以重复执行）、`p.build()`。
    - 命令行：`order create --name Desk`、`order_item create --name "Line 1"`、`order_refund create --name R1` 各得到 `id` 是 1 的记录；`order_item get 1` 的名字对；`order_item create`（不带 `--name`）失败。
    - HTTP：`/orders`、`/order_items`、`/order_refunds` 各走一遍新建（201）、取一条、修改、分页列出、删除（204）、再取是 404；`POST /order_items` 名字是空白时 422。
    - `go tool drugox module consumer add order --connection main --topic mall.paid --group order.mall-paid`：输出里没有 `by hand`；之后 `p.check()` 仍然通过。
  - **`example module`**：`newProject(t, "--profile", "lite")`，执行 `module resource add book book_tag`。
    - `p.check()`、`p.init()`、`p.build()`。
    - `book_tag create --name a` 成功；起服务后 `GET /book_tags/999` 和 `GET /books/999` 都是 404，两个响应体不一样（各是各的提示）；`GET /books` 仍然正常。
  - **`without serve`**：用 `--commands` 生成没有 `serve` 的项目（参数的写法看 `e2e_commands_test.go`），`moduleNew` 一个模块再加资源：`entry` 里没有 `*_http.go`，`p.check()` 通过，新资源的命令能用。
- [x] 6.3 跑 `TestE2EResourceAdd`。失败时先分清是测试写错了还是命令生成的代码有问题：后者不要改测试去迁就，停下来在文件末尾写明现象（命令、报错、涉及的文件），交回去修第 2、4、5 章的代码。

## 不要做

- 不改 `cmd/drugox/internal/cli/` 的代码和别的端到端测试文件；要加辅助函数时写在这个新文件里。
- 不为了让测试通过而放宽断言（如去掉 `p.check()`、不检查 `by hand`）。
- 不测分租户的项目：命令拒绝它们，单元测试已经覆盖。

## 怎么算做完

- 第一、二条：格式和带 `e2e` 标签的 `go vet` 通过。
- 第三条：`TestE2EResourceAdd` 的三个子测试通过。它们证明：加了一个、两个资源的项目能编译、项目自己的测试通过、迁移能执行、新旧资源的命令和接口都能用，示例模块也能加，加完后 `consumer add` 仍然自动注册。

## 做完后的说明

2026-12-25 做完 6.1、6.2。6.3 留到统一验证时执行：开发期间按要求没有执行 `go vet` 和 `go test`，`TestE2EResourceAdd` 还没有跑过。执行过的只有 `gofmt -l cmd/drugox`（无输出）、`go build -tags e2e ./cmd/drugox/`、`go list -tags e2e -test -export ./cmd/drugox/`（测试文件能编译）。

**新文件 `cmd/drugox/e2e_resource_test.go`**

- 用的现成工具：`newProject`、`p.moduleNew`、`p.check`、`p.init`、`p.build`、`p.app`、`p.appFails`、`p.serve`、`p.read`、`p.write`、`p.files`、`run`、`runIn`、`expect`、`decode`，类型 `product`、`book`、`list`。
- 自己加的（都在这个文件里）：`p.resourceAdd(模块, 资源)`、`p.snapshot(目录...)` 和 `assertSameFiles`（重复加资源后比较 `cmd`、`config`、`internal`、`migrations` 下的全部文件）、`routeCount`（数 `route list` 里某个模块在一个路径下的路由）、`resourceCRUD`（一个资源的 HTTP 全套）、类型 `problem`（错误响应的 `detail`）。

**比步骤多做的断言**

- `generated module`：输出里有 `Changed files:\n  internal/module/order/module.go`；迁移文件名整个按正则比（`000002_<日期>_create_order_items.order.sqlite.sql`、`000003_..._create_order_refunds...`）；`migrate status` 是 `000003 000003 -`；`order_item list` 的总数；`route list` 里三个路径各五条、都属于模块 `order`；HTTP 的全套里多了修改后的响应体、第 2 页是 1 号（按 ID 倒序）、删除不存在的记录是 404；`consumer add` 的输出里有 `Added the handling of topic mall.paid to module order, consumer group order.mall-paid`。
- `example module`：输出里有 `internal/module/book/translations/zh-CN.toml`；迁移是 `000002_<日期>_create_book_tags.book.sqlite.sql`；`cmd/app/main.go` 没变；`book_tag get 999` 的报错里有“记录不存在”（补进 `book` 翻译文件的译文用上了）；两个 404 比的是响应体的 `detail`（`Record not found` 和 `Book not found`）；先用 `book add` 登记一本书再查 `/books`；`/book_tags` 也走一遍 HTTP 全套。
- `without serve`：用的是 `--commands migrate`（第 5 章试过的写法）；输出里没有 `curl`；`entry` 里没有名字带 `http` 的文件、有 `order_item_cmd.go`；`--help` 里有 `migrate`、`order`、`order_item`，没有 `serve`；`migrate status` 是 `000002 000002 -`。

**和步骤不一样的地方**

- “两个响应体不一样”改成比 `detail`：响应体里有请求路径和请求 ID，整个比的话怎样都不一样，证明不了什么。

**第一次跑可能要调的断言**

- `example module` 的 `p.check()`：第 5 章在 `lite` 的项目里是 `go mod tidy` 之后才 `go build` 的。测试里没有执行 `go mod tidy`；如果不执行就编译不过，是命令（或它的“下一步”）要处理的事，不要在测试里补一句 `go mod tidy` 迁就。
- `migrate status` 的两条正则照 `e2e_commands_test.go`、`e2e_business_test.go` 里的写法，只把序号换成 `000003`、`000002`。
- `route list` 的条数：按“方法、路径、模块”三列数，日志行混进标准输出时不受影响，但列数变了就数不到。
- `book_tag get 999` 的“记录不存在”：靠应用的命令行按默认语言 zh-CN 报错（`TestE2ELite` 里 `book add` 的报错是中文）。
- `consumer add` 那句 `Added the handling of ...` 照 `module_consumer.go` 的原文写的，没有实际执行过这组参数。

**统一验证的结果（2026-12-25）**

- 6.3 已执行：`TestE2EResourceAdd` 的三个子测试第一次就通过，上面列的断言都没有调；全部端到端测试也通过。
