---
id: ch02
title: book 和 bookimport 改成新的分层类型
part: 1
depends_on: []
status: done
touches:
  - templates/profiles/lite/internal/module/book/**
  - templates/profiles/queue/internal/module/book/**
  - templates/profiles/standard/internal/module/book/**
  - templates/profiles/standard-queue/internal/module/book/**
  - templates/profiles/saas/internal/module/book/**
  - templates/profiles/queue/internal/module/bookimport/**
verify:
  - 'test -z "$(gofmt -l templates/profiles)"'
  - 'go vet ./templates/profiles/...'
  - 'go test -count=1 ./templates/profiles/lite/internal/module/book/... ./templates/profiles/queue/internal/module/book/... ./templates/profiles/standard/internal/module/book/... ./templates/profiles/standard-queue/internal/module/book/... ./templates/profiles/saas/internal/module/book/... ./templates/profiles/queue/internal/module/bookimport/... ./templates/'
  - 'test -z "$(grep -rnE "[A-Za-z]+(Request|Reply)\b" templates/profiles/lite/internal/module/book templates/profiles/queue/internal/module/book templates/profiles/standard/internal/module/book templates/profiles/standard-queue/internal/module/book templates/profiles/saas/internal/module/book templates/profiles/queue/internal/module/bookimport --include="*.go" | grep -vE "http\.Request|NewRequest|BadRequest")"'
  - 'test -z "$(grep -ln "mvalid.Validate" templates/profiles/*/internal/module/book/service/*.go templates/profiles/*/internal/module/book/entry/*.go)"'
  - 'test -z "$(grep -rn "Available: b.Copies" templates/profiles/*/internal/module/book/data)"'
---

## 目标

图书模块 `book`（五个 profile 里各一份）和导入模块 `bookimport`（只在 `queue` 里）按下面的约定写。登记、修改的校验和“新书的可借册数等于册数”都在 `biz`。接口的 JSON 和命令行的输出不变。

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

- `book` 在 `lite`、`queue`、`standard`、`standard-queue`、`saas` 五个 profile 里。`templates/profiles_test.go` 的 `TestProfilesInSync` 要求同一个路径的文件一字不差，只有名单 `different` 里的可以不同：
  - `service`、`biz`、`entry` 五份完全一样，改一份后原样抄到另外四份（导入路径里的 profile 名不同，测试会忽略）。
  - `data/book_test.go`、`module.go`：`lite`、`queue` 和别的不同（它们没有 `stock` 包，测试用 `lend` 直接改可借册数）。
  - `data/book.go`、`data/book_test.go`、`data/data.go`、`data/doc.go`、`module.go`：`saas` 和别的不同（读写放在 `r.data.db.Use`、`Transaction` 的回调里）。
- 现在的写法：
  - `service/book.go`：5 个 `XxxRequest`、5 个 `XxxReply`、共用的 `Book`。`UpdateBook`、`ListBook` 在 `service` 里校验；`RegisterBook` 把请求拼成一个只填了三个字段的 `biz.Book` 交给 usecase。
  - `biz/book.go`：私有的 `registration`（带校验标签）和 `prepare` 负责登记的整理和校验；`RegisterBook(ctx, *Book)`、`RegisterBookIfAbsent(ctx, *Book)`、`UpdateBook(ctx, *Book)`、`ListBook(ctx, page, size)`。
  - `data/book.go`：`Save`、`SaveIfAbsent` 里各写了一遍 `Available: b.Copies`。
- `bookimport` 在 `templates/profiles/queue/internal/module/bookimport/`，只有 `entry` 和 `service` 两个包，没有自己的 `biz`：`service/book_import.go` 有 `ImportBooksRequest`、`ImportBooksReply` 和消息的类型 `Item`；`ImportBooks` 用 `mvalid.Validate` 检查批次大小（1~100 本）；`HandleBookImport` 调 `bookbiz.BookUsecase.RegisterBookIfAbsent`，测试里调 `books.ListBook(ctx, 1, 20)`。
- `bookimport` 是约定第 5 条的例外：它没有 `biz`，批次大小的校验留在它的 `service` 里，`ImportBooksInput` 保留 `validate` 标签。图书本身的校验仍然由 `book` 的 `biz` 做。
- `lending`、`notice` 的测试里也手写了 `&bookbiz.Book{...}` 交给 `Save`，它们由第 3、4 章改。这一章做完后那几个测试会因为可借册数是 0 而失败，是预期的，不在本章的验证里。

## 步骤

- [x] 2.1 `biz/book.go`：`registration` 改成导出的 `RegisterBookParams`；加 `UpdateBookParams`（规则照搬 `UpdateBookRequest`）、`ListBookParams`、`BookPage`；`prepare` 改成工厂 `NewBook(ctx, p RegisterBookParams) (*Book, error)`，返回的书 `Available` 等于 `Copies`。
- [x] 2.2 `biz/book.go`：`RegisterBook(ctx, p RegisterBookParams) (*Book, error)`、`RegisterBookIfAbsent(ctx, p RegisterBookParams) (bool, error)`、`UpdateBook(ctx, p UpdateBookParams) (*Book, error)`（书名去空白、校验在这里）、`ListBook(ctx, p ListBookParams) (*BookPage, error)`。`BookRepo` 不动。
- [x] 2.3 `service/book.go`：类型按约定改名、合并（`RegisterBookInput`、`UpdateBookInput`、`ListBookInput`、`BookOutput`、`ListBookOutput`）；`GetBook(ctx, id)`、`DeleteBook(ctx, id) error`；方法只做转换。
- [x] 2.4 `entry/http.go`、`entry/cmd.go` 跟着改调用。
- [x] 2.5 `data/book.go`（`saas` 的那份单独改）：加 `toRecord`，`Save`、`SaveIfAbsent` 用它，不再写 `Available: b.Copies`。查重、`ErrOnLoan` 的判断留在原处。
- [x] 2.6 测试：`biz/book_test.go` 加上 `UpdateBook`、`ListBook` 的校验用例（从 `service` 的测试挪来）和“新书全部可借”；`data/book_test.go`（三种写法各改各的）里手写的书改用 `biz.NewBook`。
- [x] 2.7 把改好的 `service`、`biz`、`entry` 和相同的 `data` 文件抄到其余 profile。
- [x] 2.8 `bookimport`：`ImportBooksRequest`、`ImportBooksReply` 改成 `ImportBooksInput`、`ImportBooksOutput`，`Item` 和批次大小的校验不动；调用 `book` 的地方按新签名改（`RegisterBookIfAbsent(ctx, bookbiz.RegisterBookParams{...})`、`ListBook(ctx, bookbiz.ListBookParams{...})`）；测试跟着改。
- [x] 2.9 两个模块各包的 `doc.go` 和注释跟上。

## 不要做

- 不改 HTTP 的路径、状态码、JSON 字段，不改命令行的参数和输出，不改导入消息的格式。
- 不改 `BookRepo`、`bookRepo`、`Data`、`record` 的名字和签名，不改 `stock` 包。
- 不把 ISBN 查重、`ErrOnLoan` 的判断搬出 `data` 的事务。
- 不改 `lending`、`notice` 的文件，不改 `templates/profiles_test.go`。
- `saas` 的 `data` 不要抄成别的 profile 的写法。

## 怎么算做完

- 前三条：格式、`go vet`、五份 `book` 和 `bookimport` 的测试、`templates` 包的对照测试通过。
- 第四条：这两个模块的 Go 文件里没有 `XxxRequest`、`XxxReply`。
- 第五条：`book` 的 `service`、`entry` 里没有校验。
- 第六条：`data` 里不再算可借册数。
