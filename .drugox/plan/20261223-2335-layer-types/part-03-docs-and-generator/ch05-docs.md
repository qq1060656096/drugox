---
id: ch05
title: 文档跟上新的分层类型
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/*/AGENTS.md.tmpl
  - templates/profiles/*/docs/agent/**
  - templates/profiles/*/README.md.tmpl
  - templates/profiles/*/README.en.md.tmpl
  - templates/README.md
  - docs/**
  - cmd/drugox/README.md
  - AGENTS.md
  - README.md
  - README.en.md
verify:
  - 'go test -count=1 ./docs/ ./templates/'
  - 'test -z "$(grep -rnE --exclude=upgrade.md "[A-Za-z]+(Request|Reply)\b" --include="*.md" --include="*.tmpl" docs templates cmd README.md README.en.md AGENTS.md | grep -vE "http\.Request|BadRequest")"'
  - 'grep -q "Input" templates/profiles/standard/AGENTS.md.tmpl'
  - 'grep -q "Params" templates/profiles/standard/AGENTS.md.tmpl'
  - 'grep -q "Params" docs/guides/upgrade.md'
---

## 目标

所有文档按新的分层类型写：生成项目的 `AGENTS.md` 和 `docs/agent/` 说明、生成项目的 README、教程、架构文档、仓库的 `AGENTS.md`、升级指南。`go test ./docs/` 能通过。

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

- 代码已经在第 1~4 章改完，写文档时以代码为准：`templates/module/internal/module/product/`（样板）、`templates/profiles/standard-queue/internal/module/`（`book`、`lending`、`notice`）、`templates/profiles/queue/internal/module/bookimport/`。
- 生成项目的文档每个 profile 各有一份，`templates` 包的 `TestProfilesInSync` 要求同一个路径的文件一字不差（名单 `different` 里的除外）：改一处时所有 profile 一起改。
  - `templates/profiles/*/AGENTS.md.tmpl`：“分层”的表和“各层要做的事”现在写着“`service`：`XxxService`，各入口共用的请求和返回类型”“service：用 `mvalid.Validate` 校验请求，转成业务对象调用 usecase”。`hello` 的那份是它自己的（只有一个处理器，不分层），不改。
  - `templates/profiles/*/docs/agent/module-crud.md.tmpl`、`module-http.md.tmpl`、`module-job.md.tmpl`、`module-queue.md.tmpl`、`module-reference.md.tmpl`：给 AI 照着加功能的说明，里面的示例用 `CreateOrderRequest`、`CreateOrderReply`、`PurgeInactiveOrderRefsRequest` 等名字。
  - `templates/profiles/*/README.md.tmpl`、`README.en.md.tmpl`。
- 仓库的文档：`docs/tutorial/02-module.md`、`08-existing-kafka.md`（各有 `.en.md`，两份一一对应）、`docs/architecture.md`、`cmd/drugox/README.md`、`templates/README.md`。别的教程里讲“校验写在哪”“登记图书怎么校验”的地方也要查（搜 `mvalid.Validate`、`校验`、`Reply`）。
- 仓库的 `AGENTS.md` 的“profile 和模块样板”一节列了模块的文件组织，没有写各层的类型。
- `docs/guides/upgrade.md` 是升级指南，每次有不兼容的改动加一行。
- `go test ./docs/` 现在失败：`docs/docs_test.go` 的 `loadDocs` 遍历仓库里所有 `.md`，只跳过以 `.` 开头的目录，而根目录的 `build/`（`.gitignore` 里忽略的构建产物）里有别人放的文档，其中有坏链接。
- 文档的约定见仓库的 `AGENTS.md`“文档”一节：文档用中文；根目录的 `README.md` 和教程另有英文版，两份标题层级一一对应，改一份时同步改另一份。

## 步骤

- [x] 5.1 `docs/docs_test.go`：`loadDocs` 也跳过仓库根目录下的 `build`，注释写明原因。不改、不删 `build/` 里的任何东西。
- [x] 5.2 生成项目的 `AGENTS.md.tmpl`（除 `hello` 外六份一起改）：分层的表里写清每层收什么、返回什么、类型怎么叫；“各层要做的事”改成校验和默认值在 `biz`、`service` 只转换和发消息、`record` 只在 `data` 里面；加一条“业务对象用 `biz.NewXxx` 造”。篇幅和现在差不多，不展开讲道理。
- [x] 5.3 `docs/agent/` 的五份说明（六个 profile 一起改）：示例里的类型名、方法签名、“校验写在哪”按约定改。
- [x] 5.4 生成项目的 `README.md.tmpl`、`README.en.md.tmpl`：提到 Request、Reply 的地方改掉。
- [x] 5.5 提到 `bookimport` 的地方（`queue` 的 README、教程第 3 章）如果讲到校验：它没有自己的 `biz`，批次大小在它的 `service` 里检查，图书本身由 `book` 的 `biz` 检查。
- [x] 5.6 教程和它们的英文版、`docs/architecture.md`、`cmd/drugox/README.md`、`templates/README.md`：代码片段和说法以改完的代码为准。
- [x] 5.7 仓库的 `AGENTS.md`：在模块文件组织那一条下面加一条，写三层的类型约定（一两句话加上面那张表的内容）。
- [x] 5.8 `docs/guides/upgrade.md`：加一行，说明 `XxxRequest`/`XxxReply` 改成 `XxxInput`/`XxxOutput`、usecase 收 `XxxParams`、校验从 `service` 挪到 `biz`，以及老项目要不要跟着改（不用，是写法的约定）。

## 不要做

- 不改 Go 代码（`docs/docs_test.go` 除外），不改模块目录里的 `doc.go`。
- 不动模板语法（`{{` … `}}`）和文件里与这次无关的内容。
- 不改、不删 `build/` 目录。
- 不新建文档文件，不改文档的小节结构。

## 怎么算做完

- 第一条：文档的链接和中英文对应检查、各 profile 的对照测试通过。
- 第二条：文档里没有 `XxxRequest`、`XxxReply`（升级指南要提旧名字，除外）。
- 后三条：生成项目的 `AGENTS.md` 和升级指南里写了新的叫法。
