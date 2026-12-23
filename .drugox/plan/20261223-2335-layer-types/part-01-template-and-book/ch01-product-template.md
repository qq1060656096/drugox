---
id: ch01
title: 模块样板 product 改成新的分层类型
part: 1
depends_on: []
status: done
touches:
  - templates/module/internal/module/product/**
verify:
  - 'test -z "$(gofmt -l templates/module)"'
  - 'go vet ./templates/module/...'
  - 'go test -count=1 ./templates/module/... ./templates/'
  - 'test -z "$(grep -rnE "[A-Za-z]+(Request|Reply)\b" templates/module/internal/module --include="*.go" | grep -vE "http\.Request|NewRequest|BadRequest")"'
  - 'test -z "$(grep -ln "mvalid.Validate" templates/module/internal/module/product/service/product.go templates/module/internal/module/product/entry/*.go)"'
  - 'grep -q "func NewProduct(ctx context.Context, p CreateProductParams) (\*Product, error)" templates/module/internal/module/product/biz/product.go'
---

## 目标

`drugox module new` 的样板模块 `product` 按下面的约定写：`service` 收 Input、返回 Output，`biz` 收 Params、返回业务对象，校验和默认值都在 `biz`，`data` 的签名不变。接口的 JSON 和命令行的输出不变。

## 约定（每章都一样，照它写）

| 层 | 方法收 | 方法返回 | 类型怎么叫 |
|---|---|---|---|
| `service` | Input | Output | `<方法名>Input`、`<资源>Output` |
| `biz` | Params | 业务对象（DO） | `<方法名>Params`、`<资源>`（如 `Book`，不加后缀） |
| `data` | 业务对象 | 业务对象 | 表的一行（PO）是私有的 `record`，只在 `data` 的函数体里用 |

**service**

1. 入参叫 `<方法名>Input`（如 `CreateProductInput`），只带 `json` 标签，不带 `validate` 标签。
2. 方法只需要一个 ID 时直接收 `id uint64`（参数名按含义起，如 `id`、`readerID`），不需要参数时只收 `ctx`，都不建 Input。
3. 一个资源一个 `<资源>Output`（如 `ProductOutput`，就是原来 `service` 包里的 `Product`）。新建、查询、修改都返回 `*<资源>Output`；列表返回 `*List<资源>Output`，字段照原来的 `ListXxxReply`；删除只返回 `error`；返回的不是单个资源时叫 `<方法名>Output`（如 `PurgeInactiveProductsOutput`）。
4. 转换函数叫 `to<资源>Output(*biz.<资源>) <资源>Output`。
5. `service` 不调用 `mvalid.Validate`，不去空白，不填默认值：把 Input 拼成 Params 调用 usecase，把结果转成 Output，该发消息的发消息。例外只有 `service/event.go`：消息的类型和对消息的校验不动。

**biz**

6. `service` 有 Input 的方法，usecase 的同名方法收 `<方法名>Params`（传值，不传指针）；`service` 直接收 id 的，usecase 也直接收 id。
7. Params 带 `validate` 标签和 `json` 标签。`json` 标签的名字是校验错误里的字段名（`mvalid` 从 `json` 标签取），和对应 Input 的一样；Input 里是 `json:"-"` 的字段这里也是。校验规则照搬原来 Request 上的，一条不多、一条不少。
8. 业务对象不带任何标签。新建用工厂 `New<资源>(ctx, p <新建方法名>Params) (*<资源>, error)`：去空白等整理、填默认值、`mvalid.Validate`、算初值；返回的对象还没有 ID 和时间。新建的 usecase 调它，再交给仓储的 `Save`。
9. 修改的 usecase：整理、校验 Params 后，把要改的字段拼成业务对象交给仓储的 `Update`，不先读出来。
10. 分页的列表：usecase 收 `List<资源>Params{Page, Size}`，默认页码和每页条数在 `biz` 里填，返回 `*<资源>Page{Items, Total, Page, Size}`（`Page`、`Size` 是填了默认值之后的）。不分页的列表返回切片。
11. 仓储接口 `XxxRepo` 的方法名和签名不变。

**data**

12. 仓储方法的签名不变：收业务对象、返回业务对象。`record` 保持私有，不出现在任何导出的签名里。
13. `toRecord`、`toBiz` 只换形状、填时间，不算业务上的值。
14. 要对着库里的数据才能判断的规则留在 `data` 的事务里，不搬：查重、借出上限、最后一册、有借出不能删等。

**entry**

15. 用 `service.<方法名>Input`，按 ID 的直接传 id，不校验。HTTP 的路径、状态码、请求和响应的 JSON，命令行的参数和输出，都和改之前一样。

**测试和注释**

16. 测试里要一个已有的业务对象时用 `biz.New<资源>` 造，不手写 `&biz.Xxx{...}` 交给仓储的 `Save`。
17. 校验的测试跟着校验走：从 `service` 的测试挪到 `biz` 的测试，用例不减少。
18. 注释用中文，导出的标识符的注释以名字开头；测试名、断言说明、错误信息用英文。注释里不再出现 `XxxRequest`、`XxxReply`。

## 背景

- 样板在 `templates/module/internal/module/product/`：`service/product.go`、`service/event.go`、`biz/product.go`、`biz/biztest/repo.go`、`data/product.go`、`data/data.go`、`entry/http.go`、`entry/cmd.go`、`entry/consumer.go`、`module.go`，每个包一个 `doc.go`，各有测试。
- 现在的写法：`service/product.go` 里 6 个 `XxxRequest`、6 个 `XxxReply` 和一个共用的 `Product`；`CreateProduct`、`UpdateProduct`、`ListProduct` 在 `service` 里去空白、`mvalid.Validate`、填默认页码（常量 `defaultPage`、`defaultSize`）；`biz` 的 `CreateProduct(ctx, *Product)` 只补状态的默认值。
- 文件里有功能标记 `//drugox:if crud`、`//drugox:if queue`、`//drugox:if job` 到 `//drugox:end`：生成器按 `module new` 的参数保留或删掉这些段。新加的类型和函数要放在对的段里，例如 `PurgeInactiveProductsOutput` 只在 `job` 段里，`service/event.go` 不能用到只在 `crud` 段里才有的东西。
- 生成器改名时把 `Product`、`product` 整词替换成新模块的名字，所以新名字里资源名照常写 `Product`（`ProductOutput`、`CreateProductParams`、`NewProduct`、`ProductPage`）。
- `saas` 的 `internal/infra/idb/doc.go` 和 `cmd/drugox/e2e_tenancy_test.go` 里有一套按原文匹配的补丁，对着 `data/product.go`、`data/data.go`、`module.go`、`entry` 里处理错误的函数改。它们由第 6 章跟着改，这一章只要少动这些文件里和本章无关的代码。

## 步骤

- [x] 1.1 `biz/product.go`：加 `CreateProductParams`、`UpdateProductParams`、`ListProductParams`（标签照约定第 7 条，规则照搬 `service` 里对应的 Request）、`ProductPage`、工厂 `NewProduct`。默认页码和每页条数的常量从 `service` 挪过来。
- [x] 1.2 `biz/product.go`：usecase 改签名。`CreateProduct(ctx, p CreateProductParams) (*Product, error)` 调 `NewProduct` 再 `Save`；`UpdateProduct(ctx, p UpdateProductParams) (*Product, error)` 整理、校验后拼业务对象交给 `Update`；`ListProduct(ctx, p ListProductParams) (*ProductPage, error)`；`GetProduct`、`DeleteProduct` 不变；`PurgeInactiveProducts` 不变。`ProductRepo` 不动。
- [x] 1.3 `service/product.go`：类型按约定第 1~4 条改名、合并；方法按第 5 条只做转换。`GetProduct(ctx, id uint64) (*ProductOutput, error)`、`DeleteProduct(ctx, id uint64) error`、`PurgeInactiveProducts(ctx) (*PurgeInactiveProductsOutput, error)`。新建后发事件的那一段照旧，传 `ProductOutput`。
- [x] 1.4 `entry/http.go`、`entry/cmd.go`、`module.go`（任务里调用 `PurgeInactiveProducts` 的地方）跟着改调用。
- [x] 1.5 `data/product.go`：对照约定第 13 条检查 `toRecord`、`Save`、`Update`，有算业务值的挪到 `NewProduct`；没有就不动。
- [x] 1.6 测试：`service/product_test.go` 里的校验用例挪到 `biz/product_test.go`；手写 `&biz.Product{...}` 交给 `Save` 的地方（`data/product_test.go`、`biz/biztest/repo_test.go`）改用 `biz.NewProduct`；`entry` 的测试只改调用，断言的状态码和 JSON 不改。
- [x] 1.7 四个包的 `doc.go` 和文件里的注释跟上：不再提 Request、Reply、“service 校验”。

## 不要做

- 不改 HTTP 的路径、状态码、JSON 字段，不改命令行的参数和输出。
- 不改 `ProductRepo`、`productRepo`、`Data`、`record` 的名字和签名，不改 `service/event.go` 里消息的类型和校验。
- 不删、不挪功能标记；不改 `data/product.go`、`data/data.go` 里和本章无关的代码。
- 不动 `templates/module/` 下的 `internal/infra/idbtest` 和 `migrations`。
- 不引入值对象、聚合、事务的抽象。

## 怎么算做完

- 前三条：格式、`go vet`、样板自己的测试和 `templates` 包的对照测试通过。
- 第四条：样板的 Go 文件里（代码和注释）没有 `XxxRequest`、`XxxReply`。
- 第五条：`service/product.go` 和 `entry` 里没有校验。
- 第六条：`biz` 里有约定的工厂 `NewProduct`。
