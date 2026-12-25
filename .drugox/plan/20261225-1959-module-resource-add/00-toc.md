# 给已有的模块加一个资源：drugox module resource add

## 目标

做完后：

- 在生成项目的根目录执行 `drugox module resource add <模块> <资源>`（如 `drugox module resource add order order_item`），已有的模块里多出一张表的增删改查：四层代码、测试、迁移、译文，并接进模块的 `module.go`。
- 代码和 `drugox module new <资源>` 生成的来自同一份样板 `product`，只是放进已有的模块、重名的名字带上资源名。
- 只加不改：模块原有的代码、注释、迁移都不动；定不了 `module.go` 里的插入位置时，代码照样生成，要加的几行打印出来。
- 加完后 `make check` 通过，`go run ./cmd/app <资源> create --name test` 和 `/<资源复数>` 的接口能用。
- 有两个 service 的模块，`drugox module consumer add` 仍能自动注册消费组。
- 生成项目的 `AGENTS.md`、`docs/agent/`、README 和仓库的文档都写的是新命令。
- `go test ./...`（包括 `./docs/`）和端到端测试 `TestE2EResourceAdd` 通过。

## 现状

**影响面**

- `drugox module` 下只有 `new` 和 `consumer add`（`cmd/drugox/internal/cli/module.go`）。`module new` 发现模块目录已存在就报错。
- 现在给已有模块加资源靠手工：生成项目的 `docs/agent/module-crud.md`（样板 `templates/profiles/<名字>/docs/agent/module-crud.md.tmpl`，8 个 profile 各一份，一字不差）让人先生成一个参照模块，再把代码移过去。
- 提到这份说明或“再加一个资源”的地方：各 profile 的 `AGENTS.md.tmpl`、`README.md.tmpl`、`README.en.md.tmpl`、`docs/agent/module-reference.md.tmpl`，`docs/tutorial/02-module.md` 和 `.en.md`，`cmd/drugox/internal/cli/agent_docs_test.go`。

**怎么接起来的**

- 样板在 `templates/module/internal/module/product/`，功能标记 `//drugox:if crud|http|queue|job|consume` 决定留下哪些代码。`fileMaker`（`cmd/drugox/internal/cli/generate.go`）按功能渲染文件、换名字；`forms.pairs`（`rename.go`）给出 `product` 各个词形的替换对。
- `module consumer add`（`module_consumer.go`）是往已有模块里加代码的先例：渲染样板 → 用 `gomerge.go` 的 `goFile`、`goEditor` 把声明抄进已有文件 → 在 `module.go` 里找位置插入，找不到就打印出来 → 用 `addPlan`（`stack_add.go`）和 `applyOrUndo` 写文件，失败时撤销。
- 模块的 `module.go` 里，`Module()` 返回一个 `app.Module{...}`：`Boot` 按 `data → biz → service` 创建并赋给函数开头声明的 `var svc *service.XxxService`，`Routes`、`Commands` 用它。`moduleLiteral`、`serviceVars`（`module_consumer.go`）和 `keyValue`（`builtins.go`）已经能找到这些位置。
- 迁移文件名是 `<序号>_<日期>_<名字>.<模块>.<数据库>.sql`，`lastMigration`、`migrationName`、`moduleMigrations`（`generate.go`）负责序号和取样板的迁移。

**测试现状**

- 生成器的单元测试：`go test ./cmd/drugox/internal/cli/`。`newProject(t, 参数...)` 在临时目录生成项目，`moduleNew`、`consumerAdd`、`projectFiles`、`changedFiles`、`assertOnlyAdded` 是现成的工具（`new_test.go`、`module_new_test.go`、`module_consumer_test.go`、`queue_test.go`）。这些测试不编译生成的项目。
- 端到端：`go test -tags e2e -timeout 30m ./cmd/drugox/`，真的生成项目、编译、跑测试、起服务（`e2e_test.go` 的 `project`）。
- `templates` 包的 `TestProfilesInSync` 要求各 profile 同一路径的文件一字不差；`go test ./docs/` 检查文档的链接和中英文对应。

**试过的结果（2026-12-25，在临时项目里）**

把 `module new order_item --no-register` 生成的代码按下面“约定”的改名规则合进两个模块：`empty` 项目里 `module new` 生成的 `order`，`lite` 项目的示例模块 `book`（加 `book_tag`）。两边 `go vet ./...`、模块的测试、`migrate up`、`<资源> create` 都通过，路由都注册在原模块下。当时 `module.go` 是按固定文字改的，自动找插入位置没有试过，所以放在第 1 篇先做（第 2 章）。

- 两个模块同一个包里重名的包级名字有 40 多个，都在“约定”的表里。
- `book` 的 `httpError` 把 `biz.ErrNotFound` 写成 “Book not found”：错误和处理错误的函数不能共用。
- `book` 的 `translations/zh-CN.toml` 缺样板的 9 条译文，不补的话新资源的 `entry` 测试失败。
- 合并后模块有两个 service 变量，`module consumer add` 报 `Module has 2 service variables`，只打印代码不注册。

**好几处都要动的文件**

- `cmd/drugox/internal/cli/module_resource.go` 和它的测试：第 4、5 章先后改，第 5 章依赖第 4 章。
- `cmd/drugox/internal/cli/translations/`：第 4 章加错误信息的译文，第 5 章加帮助和输出的译文，先后改。
- `cmd/drugox/README.md`：只在第 8 章改（包括第 3 章改了行为的那一条）。
- `cmd/drugox/internal/cli/agent_docs_test.go`：只在第 7 章改。

## 确认过的结论

用户在 2026-12-25 确认：

1. 命令叫 `drugox module resource add <模块> <资源>`，不叫 `crud`：建表、建各层代码，加的是一个资源；项目文档一直叫“资源”。`docs/agent/module-crud.md` 跟着改名 `module-resource.md`。样板内部的功能标记 `crud` 不改。
2. 业务上的名字各用各的：新资源的错误、状态常量、处理错误的函数都带资源名（`ErrOrderItemNotFound`、`orderItemHTTPError`），只共用和业务无关的工具。
3. 命令行是并列的 `order_item create`，不挂在模块的命令下面；路由是 `/order_items`。
4. 第一版不带 `--with-queue`、`--with-job`。
5. 分租户的模块（`data` 包有 `Tenancy`，如 `tenant-db` 的模块、`saas` 的 `goods`）和没有 `data` 包的模块（如 `--consume` 生成的）先报错并说明原因。
6. 样板 `product` 和示例模块的写法不改；改名在渲染好的样板上做，不碰用户的代码。
7. 自动改 `module.go` 是唯一没验证的部分，放在第 1 篇先做；做不到的情况退成“打印出来手工加”。

写计划时补的细节（用户还没看过）：

- `defaultPage`、`defaultSize` 也带资源名（`defaultOrderItemPage`、`defaultOrderItemSize`）：目标模块可能改过自己的默认值，共用的话新资源的帮助文字和测试会对不上。
- 错误信息的前缀照 `module new <资源>` 生成的，是资源名（`order_item: create: ...`），不改成模块名。
- 资源名不能和模块名相同，也不能和项目里已有的模块同名（命令名会撞）。
- 目标模块的迁移分在几个分组时报错；只在一个分组时新迁移放那个分组，还没有迁移时放 `default`。
- 目标模块的 `data.NewData` 不是 `func NewData(db *gorm.DB) *Data`、或者某个共用工具的签名和样板不一样时报错，什么都不改。

## 约定（各章都按它写）

下面用模块 `order`、资源 `order_item`（复数 `order_items`，类型名 `OrderItem`，小驼峰 `orderItem`）举例。

**文件放在哪**（相对 `internal/module/order/`）

| 样板里 | 目标模块里 |
| --- | --- |
| `biz/product.go`、`data/product.go`、`service/product.go` 和各自的测试 | 同一层的 `order_item.go`、`order_item_test.go` |
| `biz/biztest/repo.go`、`repo_test.go` | `biz/biztest/order_item.go`、`order_item_test.go` |
| `entry/http.go`、`http_test.go`（应用有 `serve` 时） | `entry/order_item_http.go`、`order_item_http_test.go` |
| `entry/cmd.go`、`cmd_test.go` | `entry/order_item_cmd.go`、`order_item_cmd_test.go` |
| `service/imports_test.go` | 目标没有 `TestNoTransportImports` 时照抄，有就不要 |
| 各层的 `doc.go` | 只在目标的那个目录还没有 Go 文件时加 |
| `data/data.go`、`module.go`、`entry/consumer*.go`、`service/event*.go` | 不要 |
| `translations/zh-CN.toml` | 目标的 `translations/zh-CN.toml` 里没有的条目补进去 |
| 迁移 `..._create_products.product.<数据库>.sql` | `migrations/<分组>/<下一个序号>_<当天>_create_order_items.order.<数据库>.sql` |

**名字**

带资源名的名字（`OrderItem`、`CreateOrderItemParams`、`orderItemRepo`、`NewOrderItemRepo`、`toOrderItemOutput` 等）照 `module new order_item` 生成的，不变。其余的包级名字：

| 包 | 样板里 | 新资源里 |
| --- | --- | --- |
| `biz` | `ErrNotFound`、`StatusActive`、`StatusInactive` | `ErrOrderItemNotFound`、`OrderItemStatusActive`、`OrderItemStatusInactive` |
| `biz` | `defaultPage`、`defaultSize` | `defaultOrderItemPage`、`defaultOrderItemSize` |
| `biz` 测试 | `recordRepo`、`TestUsecaseDefaultStatus`、`TestUsecaseReturnsRepoErrors` | `orderItemRecordRepo`、`TestOrderItemUsecaseDefaultStatus`、`TestOrderItemUsecaseReturnsRepoErrors` |
| `biz/biztest` | `Repo`、`NewRepo`、`TestRepoLifecycle`、`TestRepoFailures` | `OrderItemRepo`、`NewOrderItemRepo`、`TestOrderItemRepoLifecycle`、`TestOrderItemRepoFailures` |
| `data` | `record`、`toRecord`、`find`、`TestRepo` | `orderItemRecord`、`toOrderItemRecord`、`findOrderItem`、`TestOrderItemRepo` |
| `service` 测试 | `newService`、`TestStorageErrors` | `newOrderItemService`、`TestOrderItemStorageErrors` |
| `entry` | `HTTP`、`NewHTTP`、`httpError` | `OrderItemHTTP`、`NewOrderItemHTTP`、`orderItemHTTPError` |
| `entry` | `Command`、`createCommand`、`getCommand`、`listCommand`、`cmdError` | `OrderItemCommand`、`createOrderItemCommand`、`getOrderItemCommand`、`listOrderItemCommand`、`orderItemCmdError` |
| `entry` 测试 | `TestHTTP`、`TestHTTPStorageError`、`newTestRouter`、`TestCommand`、`runCommand`、`seed` | `TestOrderItemHTTP`、`TestOrderItemHTTPStorageError`、`newOrderItemTestRouter`、`TestOrderItemCommand`、`runOrderItemCommand`、`orderItemSeed` |

共用的工具（目标模块有就用它的、不再加；没有就从样板加上，名字不变）：

| 包 | 名字 |
| --- | --- |
| `data` | `Data`、`NewData`、`now`（目标模块必须已经有） |
| `entry` | `parseID`、`queryInt`、`printJSON` |
| `entry` 测试 | `decode`、`serve`、`zhContext` |
| `biz` 测试 | `fieldErrors` |
| `biz/biztest` | `ErrStorage` |

**接进 module.go 的四处**

```go
var orderItemSvc *service.OrderItemService                                                       // Module 函数里，已有的 service 变量后面
orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo(d)))    // Boot 最后的 return nil 前面
entry.NewOrderItemHTTP(orderItemSvc).Routes(r)                                                   // Routes 的函数体末尾
entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),          // Commands 返回的列表末尾
```

**通用的规矩**

- 注释用中文；错误信息、命令行输出、帮助、测试名和断言说明用英文，错误信息小写开头、不带句号；导出的名字都要有以名字开头的注释。
- 命令显示给用户的文字用 `mlang.T`，原文是字符串字面量；改了文字后在 `cmd/drugox/internal/cli` 里执行 `go generate`，把 `translations/zh-CN.toml` 里新增的空值填上译文。
- 参数个数用 `clilang.ExactArgs`，不用 `cobra.ExactArgs`。
- 不提交、不推送，除非用户另说。

# 目录

第 N 篇是文件夹 `part-NN-*`，第 N 章是文件 `chNN-*.md`。一篇做完才做下一篇；同一篇里没标依赖的章可以同时开工；每章里的节按顺序做。进度记在各章自己的文件里。

## 第1篇 打底

三章互不依赖，可以同时开工。

### 第1章 给 Go 源码加按标识符改名的工具
- 1.1 读 `gomerge.go` 和要处理的四个样板文件
- 1.2 写改名：包级名字的声明、引用和别的包里的引用
- 1.3 改注释里的名字
- 1.4 写删除声明：连同文档注释和多余的导入
- 1.5 写表格测试

### 第2章 把新资源接进模块的 module.go
- 2.1 读 `module_consumer.go` 里注册消费组的写法
- 2.2 定义 `resourceNames` 和 `resourceRegistration`
- 2.3 找四个插入位置，有一处定不了就整个返回原因
- 2.4 给出要手工加的代码
- 2.5 拿真实的 `module.go` 测：`module new` 生成的、`lite` 的 `book`、`saas` 的 `tenants` 和 `goods`

### 第3章 模块有几个 service 时 consumer add 也能自动注册
- 3.1 读 `readConsumerModule`、`newConsumerRegistration`、`add`
- 3.2 几个 service 变量时用和模块同名的那个
- 3.3 改测试

## 第2篇 命令

### 第4章 算出新资源的文件、迁移和译文
- 4.1 定义参数、计划和两个错误
- 4.2 检查名字
- 4.3 渲染样板，换词形
- 4.4 读目标模块，检查能不能加
- 4.5 按表改名，删掉目标已有的共用工具
- 4.6 算迁移
- 4.7 算要补的译文
- 4.8 `go generate`，填错误信息的译文
- 4.9 写测试，包括“样板的每个名字都有着落”

### 第5章 做成命令：接线、输出、--dry-run（依赖第4章）
- 5.1 `module resource add` 命令和参数
- 5.2 检查项目，接上第 2 章的注册，写文件，失败时撤销
- 5.3 输出和下一步
- 5.4 帮助
- 5.5 根命令的说明
- 5.6 `go generate`，填译文
- 5.7 写测试

## 第3篇 验证和文档

三章互不依赖，可以同时开工。

### 第6章 端到端测试：加了资源的项目能编译、测试、运行
- 6.1 读现有的端到端测试
- 6.2 写 `TestE2EResourceAdd`：生成的模块加两个资源、示例模块 `book`、没有 `serve` 的项目
- 6.3 跑测试，生成的代码有问题时交回去修

### 第7章 生成项目里的说明改成用新命令
- 7.1 实际跑一遍命令
- 7.2 `module-crud.md.tmpl` 改名 `module-resource.md.tmpl` 并重写，8 个 profile 一样
- 7.3 改 `module-reference.md.tmpl`
- 7.4 改 `AGENTS.md.tmpl`
- 7.5 改中英文 README
- 7.6 改 `agent_docs_test.go`

### 第8章 仓库的文档写上新命令
- 8.1 实际跑一遍命令
- 8.2 `cmd/drugox/README.md` 加一节，改相关的几句
- 8.3 架构概览的生成器表加一行
- 8.4 `templates/README.md`
- 8.5 教程第 2 章中英文
- 8.6 搜一遍过时的说法
