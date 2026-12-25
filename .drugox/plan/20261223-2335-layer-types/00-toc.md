# 模块三层的类型：service 用 Input/Output，biz 用 Params 和业务对象，data 收发业务对象

## 目标

做完后：

- 模块样板 `product` 和图书示例模块 `book`、`bookimport`、`lending`、`notice` 都按同一个公式写：

  ```
  service = Input  → Output
  biz     = Params → 业务对象（DO）
  data    = 业务对象 → 业务对象      表的一行（PO）record 只在 data 里面
  ```

- 校验、整理、默认值、算出来的初值都在 `biz`；业务对象由工厂 `biz.NewXxx` 造。
- 接口的 JSON、HTTP 状态码、命令行的参数和输出、队列里消息的格式都和现在一样。
- 生成项目的 `AGENTS.md` 和说明、教程、仓库的 `AGENTS.md` 写的是新约定。
- `go test ./...`（包括 `./docs/`）和全量端到端测试通过。

## 现状

**影响面**

- 样板 `templates/module/internal/module/product/`：`service/product.go` 有 6 个 `XxxRequest`、6 个 `XxxReply` 和共用的 `Product`，其中 4 个 Reply 只是包了一层。`drugox module new` 生成的每个模块都从它来。
- 示例模块，每个 profile 各有一份、同一个路径的文件一字不差（`templates/profiles_test.go` 的 `different` 里的除外）：
  - `book`：`lite`、`queue`、`standard`、`standard-queue`、`saas`，5 对 Request/Reply。
  - `bookimport`：只在 `queue`，1 对，直接调用 `book` 的 usecase。
  - `lending`：`standard`、`standard-queue`、`saas`，7 对。
  - `notice`：`standard-queue`、`saas`，4 对。
  - `hello` 的 `hello` 模块只有一个处理器，不分层，不在范围里。
- 规则现在散在三层：`product`、`lending`、`notice` 和 `book` 的修改在 `service` 里校验；`book` 的登记在 `biz` 里校验（私有的 `registration` 和 `prepare`），因为 `bookimport` 不经过 `book` 的 `service`；“新书的可借册数等于册数”在 `book/data/book.go` 的 `Save`、`SaveIfAbsent` 里各写一遍。
- 测试里手写业务对象交给仓储 `Save` 的有 15 处（`book/data`、`lending/data`、`notice/service`、`product/data`、`product/biz/biztest`）。

**怎么接起来的**

- 每个模块的 `module.go` 在 `Boot` 里按 `data → biz → service` 创建，再把 `service` 交给 `entry` 的各个入口；`entry` 用 `service` 的类型解码请求、编码响应。
- 别的模块通过 `book.NewUsecase` 拿到 `biz.BookUsecase`：`bookimport` 调 `RegisterBookIfAbsent`，测试里调 `ListBook`。`lending`、`notice` 的测试直接用 `book` 的仓储造书。
- 生成器 `cmd/drugox/internal/cli/module_new.go` 把样板里的 `Product`/`product` 换成新模块名，按功能标记 `//drugox:if crud|queue|job` 取舍代码段。
- `templates/profiles/saas/internal/infra/idb/doc.go` 和 `cmd/drugox/e2e_tenancy_test.go` 里有一套按样板原文匹配的补丁（把生成的模块改成分租户），其中两处引用了 `service.PurgeInactiveProductsRequest`。
- 校验错误里的字段名取自结构体的 `json` 标签（`mvalid/mvalid.go` 的 `RegisterTagNameFunc`）。

**测试现状**

- 各模块每层都有测试，`entry` 的测试断言状态码和 JSON。`go test ./templates/...` 跑样板和所有 profile。
- `templates` 包：`TestProfilesInSync`（各 profile 的文件一致）、`TestModuleLayout`（模块的文件组织）。
- 生成器：`go test ./cmd/drugox/internal/cli/`，`module_new_test.go` 第 111 行断言了生成的方法签名。
- 端到端：`go test -tags e2e -timeout 30m ./cmd/drugox/`，约 5 分钟。
- `go test ./docs/` 现在失败，原因是被忽略的 `build/` 目录里有坏链接，和这次改动无关；第 5 章让检查跳过这个目录。

**好几处都要动的文件**

- `templates/profiles_test.go`（名单）：只在第 7 章改。
- 仓库的 `AGENTS.md`、`docs/guides/upgrade.md`：只在第 5 章改。
- `templates/profiles/saas/internal/infra/idb/doc.go`：只在第 6 章改。
- 各模块的 `module.go`：在各自的那一章改。

## 确认过的结论

用户在 2026-12-23 确认（“都按建议”）：

1. 公式是 `service = input/output、biz = param/do、data = do,do`，PO 在 `data` 内部。
2. 类型名不带 DO、PO、DTO 这类后缀：业务对象叫 `biz.Book`，表的行叫私有的 `record`。
3. 参数对象用复数，叫 `<方法名>Params`。
4. 只有一个 ID 或没有参数的方法不建 Input。
5. Params 同时带 `validate` 和 `json` 标签，业务对象不带任何标签。
6. 挪到 `biz` 的是校验、整理、默认值和算出来的初值；要对着库里的数据判断的规则（查重、借出上限、最后一册、有借出不能删）留在 `data` 的事务里。
7. 修改不改成“先读出来、改、再存”，仓储的 `Update` 照现在的写法。
8. 消息的类型和对消息的校验不动。
9. 范围是样板加四个示例模块，`hello` 不动；生成器测试、`saas` 的租户补丁、文档跟着改。
10. 文档检查跳过 `build/` 目录，不动这个目录。

写计划时补的四个细节（用户还没看过）：

- usecase 的入参和 `service` 一一对应：`service` 有 Input 的方法，usecase 就收同名的 Params；`service` 直接收 id 的，usecase 也直接收 id。
- `bookimport` 没有自己的 `biz` 包，批次大小（1~100 本）的校验留在它的 `service` 里，是“service 不校验”的唯一例外。
- `notice` 的 `service` 只有一个文件，处理消息的方法和对消息的校验留在原处。
- 分页的列表，usecase 返回 `<资源>Page{Items, Total, Page, Size}`，因为默认页码和每页条数挪到了 `biz`，`service` 要拿到填过默认值的页码。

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

# 目录

## 第1篇 样板和 book

### 第1章 模块样板 product 改成新的分层类型
- 1.1 biz 加 Params、ProductPage、工厂 NewProduct
- 1.2 usecase 改签名
- 1.3 service 的类型改名、合并，方法只做转换
- 1.4 entry 和 module.go 跟着改调用
- 1.5 检查 data 里有没有业务上的值
- 1.6 测试：校验的用例挪到 biz，造对象走工厂
- 1.7 doc.go 和注释

### 第2章 book 和 bookimport 改成新的分层类型
- 2.1 biz 加 RegisterBookParams 等，prepare 改成工厂 NewBook
- 2.2 usecase 改签名
- 2.3 service 的类型改名、合并
- 2.4 entry 跟着改调用
- 2.5 data 加 toRecord，不再算可借册数
- 2.6 测试
- 2.7 抄到其余 profile
- 2.8 bookimport 跟着改
- 2.9 doc.go 和注释

## 第2篇 其余示例模块

### 第3章 lending 改成新的分层类型
- 3.1 biz 加 Params 和工厂 NewReader，usecase 改签名
- 3.2 service 的类型改名、合并
- 3.3 entry 和 module.go 跟着改调用
- 3.4 测试
- 3.5 抄到其余 profile
- 3.6 doc.go 和注释

### 第4章 notice 改成新的分层类型（依赖第3章）
- 4.1 biz 加 Params，usecase 改签名
- 4.2 service 的类型改名，处理消息的部分不动
- 4.3 entry 和 module.go 跟着改调用
- 4.4 测试
- 4.5 抄到另一个 profile
- 4.6 doc.go 和注释

## 第3篇 文档和生成器

### 第5章 文档跟上新的分层类型
- 5.1 文档检查跳过 build/
- 5.2 生成项目的 AGENTS.md
- 5.3 docs/agent 的五份说明
- 5.4 生成项目的 README
- 5.5 讲到 bookimport 校验的地方
- 5.6 教程、架构、命令和样板的说明
- 5.7 仓库的 AGENTS.md
- 5.8 升级指南

### 第6章 生成器测试和租户补丁跟上样板
- 6.1 生成器测试的断言
- 6.2 生成器里依赖样板原文的地方
- 6.3 idb/doc.go 的逐步补丁
- 6.4 端到端测试里同样的补丁
- 6.5 其余端到端测试

## 第4篇 收尾

### 第7章 全量验证和收口
- 7.1 跑全部检查
- 7.2 对照测试的名单
- 7.3 搜漏网的旧写法
- 7.4 生成一个项目看一眼
- 7.5 写报告

读法：四篇按顺序做。第1篇的两章可以同时开工；第2篇的第4章要等第3章；第3篇的两章可以同时开工；进度记在每章文件头的 `status` 里。
