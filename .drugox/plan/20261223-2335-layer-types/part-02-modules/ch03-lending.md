---
id: ch03
title: lending 改成新的分层类型
part: 2
depends_on: []
status: done
touches:
  - templates/profiles/standard/internal/module/lending/**
  - templates/profiles/standard-queue/internal/module/lending/**
  - templates/profiles/saas/internal/module/lending/**
verify:
  - 'test -z "$(gofmt -l templates/profiles)"'
  - 'go vet ./templates/profiles/...'
  - 'go test -count=1 ./templates/profiles/standard/internal/module/lending/... ./templates/profiles/standard-queue/internal/module/lending/... ./templates/profiles/saas/internal/module/lending/... ./templates/'
  - 'test -z "$(grep -rnE "[A-Za-z]+(Request|Reply)\b" templates/profiles/standard/internal/module/lending templates/profiles/standard-queue/internal/module/lending templates/profiles/saas/internal/module/lending --include="*.go" | grep -vE "http\.Request|NewRequest|BadRequest")"'
  - 'test -z "$(grep -ln "mvalid.Validate" templates/profiles/*/internal/module/lending/service/*.go templates/profiles/*/internal/module/lending/entry/*.go)"'
---

## 目标

借阅模块 `lending`（`standard`、`standard-queue`、`saas` 各一份）按下面的约定写。接口的 JSON 和命令行的输出不变。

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

- 三份里 `service`、`entry` 完全一样；`biz/lending.go`、`data/data.go`、`data/doc.go`、`module.go` 在 `saas` 里和别的不同（见 `templates/profiles_test.go` 的 `different`）。改完后 `TestProfilesInSync` 要通过：相同的文件原样抄，`saas` 不同的文件单独改。
- 现在的写法（`service/lending.go`）：7 个 `XxxRequest`、7 个 `XxxReply`，共用的 `Reader`、`Loan`、`Policy`；`CreateReader`、`BorrowBook`、`UpdatePolicy` 在 `service` 里校验。usecase（`biz/lending.go`）：`CreateReader(ctx, *Reader)`、`GetReader(ctx, id)`、`BorrowBook(ctx, readerID, bookID)`、`ReturnBook(ctx, loanID)`、`ListLoan(ctx, readerID, activeOnly)`、`GetPolicy(ctx)`、`UpdatePolicy(ctx, *Policy)`。
- 按约定对应成：

  | 方法 | service 收 | usecase 收 | service 返回 |
  |---|---|---|---|
  | `CreateReader` | `*CreateReaderInput` | `CreateReaderParams`，经 `NewReader` | `*ReaderOutput` |
  | `GetReader` | `id` | `id` | `*ReaderOutput` |
  | `BorrowBook` | `*BorrowBookInput` | `BorrowBookParams` | `*LoanOutput` |
  | `ReturnBook` | `loanID` | `loanID` | `*LoanOutput` |
  | `ListLoan` | `*ListLoanInput` | `ListLoanParams` | `*ListLoanOutput` |
  | `GetPolicy` | 只有 `ctx` | 只有 `ctx` | `*PolicyOutput` |
  | `UpdatePolicy` | `*UpdatePolicyInput` | `UpdatePolicyParams` | `*PolicyOutput` |

- 借出上限、最后一册、应还日期都在 `data` 的事务里算（`data/lending.go` 的 `Borrow`、`Return`），这是教程第 4 章讲的内容，不搬。
- 第 2 章已经给 `book` 加了工厂 `bookbiz.NewBook(ctx, bookbiz.RegisterBookParams{...})`，可借册数由它算。`data/lending_test.go` 里手写 `&bookbiz.Book{...}` 交给 `Save` 的地方现在会得到可借册数为 0 的书，要改成用 `NewBook`。

## 步骤

- [x] 3.1 `biz/lending.go`（`saas` 的那份单独改）：加上表里的 Params 和工厂 `NewReader`，usecase 按表改签名，校验规则照搬原来的 Request。`LendingRepo` 不动。
- [x] 3.2 `service/lending.go`：类型按约定改名、合并，方法只做转换。
- [x] 3.3 `entry` 的各个文件和 `module.go` 跟着改调用。
- [x] 3.4 测试：校验的用例挪到 `biz` 的测试；`data/lending_test.go` 里造书用 `bookbiz.NewBook`，造读者用 `NewReader`。
- [x] 3.5 把相同的文件抄到另外两份，`saas` 不同的文件单独改。
- [x] 3.6 各包的 `doc.go` 和注释跟上。

## 不要做

- 不改 HTTP 的路径、状态码、JSON 字段，不改命令行的参数和输出。
- 不改 `LendingRepo` 和 `data` 里事务的写法，不改 `lending/event` 包。
- 不改 `book`、`notice` 的文件，不改 `templates/profiles_test.go`。

## 怎么算做完

- 前三条：格式、`go vet`、三份 `lending` 的测试、`templates` 包的对照测试通过。
- 第四条：`lending` 的 Go 文件里没有 `XxxRequest`、`XxxReply`。
- 第五条：`service`、`entry` 里没有校验。
