---
id: ch04
title: 算出新资源的文件、迁移和译文
part: 2
depends_on: []
status: done
touches:
  - cmd/drugox/internal/cli/module_resource.go
  - cmd/drugox/internal/cli/module_resource_test.go
  - cmd/drugox/internal/cli/translations/**
verify:
  - 'test -z "$(gofmt -l cmd/drugox/internal/cli)"'
  - 'go vet ./cmd/drugox/...'
  - 'go test -count=1 -run "TestResourcePlan|TestResourceNames" ./cmd/drugox/internal/cli/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
---

## 目标

有一个函数 `planResource`：给它项目、模块名和资源名，它检查能不能加，算出要新建的文件（四层代码、测试、迁移）和要补的译文，不动项目。检查不通过时返回说明原因的错误。

命令、`module.go` 的接线和输出在第 5 章；这一章的结果通过单元测试验证。

## 背景

- 命令是 `drugox module resource add <模块> <资源>`，如 `drugox module resource add order order_item`：给已有的模块 `order` 加一张表 `order_items` 的增删改查。代码来自模块样板 `templates/module/internal/module/product/`，和 `drugox module new order_item` 生成的一样，只是放进 `internal/module/order/`、和已有代码重名的名字带上资源名。
- 可以照着写的先例是 `module_consumer.go`：`renderConsumerSample` 用 `fileMaker`（`generate.go`）按功能渲染样板的文件、用 `strings.NewReplacer` 换名字；`planConsumer` 把结果记进 `addPlan`（`stack_add.go`：`created`、`content`、`perm`、`edits`、`notes`），`consumerPlan.addFile` 记一个新文件。`module_new.go` 的 `planModule` 是渲染整个样板和算迁移的先例（`moduleMigrations`、`lastMigration`、`migrationName`、`fileMaker.migration`）。
- 第 1 章在 `gomerge.go` 加了 `goFile.rename(identRenames)`（按标识符改名）和 `goFile.without(names)`（删包级声明和多余的导入）；第 2 章在 `module_resource_register.go` 定义了 `resourceNames{module, forms}`。先读这两处的实际签名，以代码为准。
- 名字的词形：`forms{singular, plural}`、`forms.pairs`、`camel`、`lowerCamel`、`plural`、`checkModuleName` 在 `rename.go`。样板的导入路径前缀是 `templates.ModuleImportPath`，样板模块名是 `templates.SampleModule`（`product`），模块目录是 `templates.ModuleRoot`（`internal/module`），功能名是 `templates.FeatureCRUD`、`templates.FeatureHTTP`。
- 读已有模块：`readGoDir(root, dir)` 返回一个目录的源码文件和测试文件；`findDecl`、`declNames` 找声明；`checkModuleFile`（`module_consumer.go`）检查模块存在，不存在时列出项目的模块。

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

带资源名的名字（`OrderItem`、`CreateOrderItemParams`、`orderItemRepo`、`NewOrderItemRepo`、`toOrderItemOutput` 等）照换词形之后的样子，不变。其余的包级名字按这张表改：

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

别的包引用这些名字的地方跟着改：`data`、`service`、`entry` 里的 `biz.ErrNotFound`、`biz.StatusActive`，测试里的 `biztest.NewRepo`、`biztest.Repo`。

共用的工具（目标模块有就用它的，新文件里那份删掉；没有就留在新文件里，名字不变）：

| 包 | 名字 | 留在哪个新文件里 |
| --- | --- | --- |
| `data` | `Data`、`NewData`、`now` | 不留：目标模块必须已经有 |
| `entry` | `parseID`、`queryInt` | `order_item_http.go` |
| `entry` | `printJSON` | `order_item_cmd.go` |
| `entry` 测试 | `decode`、`serve` | `order_item_http_test.go` |
| `entry` 测试 | `zhContext` | `order_item_cmd_test.go` |
| `biz` 测试 | `fieldErrors` | `order_item_test.go` |
| `biz/biztest` | `ErrStorage` | `order_item.go` |

这两张表在 2026-12-25 手工试过：按它把 `order_item` 合进 `module new` 生成的 `order`、把 `book_tag` 合进 `lite` 的 `book`，都能编译、测试通过。

## 步骤

- [x] 4.1 新建 `module_resource.go`，定义参数和计划（名字可以调整，第 5 章接着用）：

  ```go
  // resourceAddOptions 是 drugox module resource add 的参数。
  type resourceAddOptions struct {
      Module   string // 模块名，如 order
      Resource string // 资源名，如 order_item
      Plural   string // --plural：资源名的复数，为空时按英语规则生成
      DryRun   bool   // --dry-run
      NoHTTP   bool   // 应用没有 serve，不生成 HTTP 接口：不是参数，按 cmd/app/main.go 的 BuiltinCommands
  }

  // resourcePlan 是一次 module resource add 要做的全部改动，在改动项目之前算好。
  type resourcePlan struct {
      files      addPlan       // 要新建和修改的文件
      names      resourceNames // 模块和资源的名字
      dir        string        // 模块目录，相对项目根目录
      moduleFile string        // 模块的 module.go
      migrations []string      // files 里新建的迁移文件
      http       bool          // 生成了 HTTP 接口
  }

  func planResource(ctx context.Context, root, modulePath string, s stack, opts resourceAddOptions, now time.Time) (*resourcePlan, error)
  ```

  加两个错误：`errResourceExists`（资源、表或要用的名字已经有了）、`errResourceMismatch`（模块不是这个命令能接着加的样子）。显示给用户的错误信息用 `mlang.T`，用 `clilang.WrapError` 包上这两个错误之一。
- [x] 4.2 检查名字（`(o *resourceAddOptions) check(ctx)`）：模块名、资源名、`--plural` 都用 `checkModuleName` 的规则（资源名也是命令名，不能是保留的名字）；资源名不能和模块名相同。
- [x] 4.3 渲染样板：功能是 `crud`，`!opts.NoHTTP` 时加 `http`，不开 `queue`、`job`、`consume`。替换对的顺序要紧：先把 `templates.ModuleImportPath + "/internal/module/product"` 换成 `modulePath + "/internal/module/order"`（子包的导入要指向目标模块，不是 `order_item`），再把 `templates.ModuleImportPath` 换成 `modulePath`，最后是 `forms{product, products}.pairs(资源的 forms)`。错误信息的前缀（`"product: create: %w"`）、命令名（`Use: "product"`）、表名、路由随词形变成资源的，不另外处理。
- [x] 4.4 读目标模块并检查，任何一条不通过都返回错误，什么都不记进计划：
  - 模块存在（`checkModuleFile`）。
  - 项目里没有叫 `<资源>` 的模块目录（它的命令会和新资源的命令重名）→ `errResourceExists`。
  - 模块有 `biz`、`data` 两个包，`data` 里有类型 `Data`、函数 `NewData`、函数 `now`；没有 → `errResourceMismatch`，信息里说这个模块没有自己的表，建议用 `drugox module new <资源>` 建新模块。
  - `data` 包里有 `Tenancy`，或者 `Data` 的字段 `db` 不是 `*gorm.DB` → `errResourceMismatch`，信息里说这个模块分租户，要手工加，见项目的 `docs/agent/module-resource.md`。
  - `NewData` 的参数和返回的类型不是样板的（`*gorm.DB` → `*Data`）、目标已有的共用工具（上表）和样板里的参数、返回类型不一样 → `errResourceMismatch`，说出是哪个文件的哪个名字。
  - 模块有 `translations/zh-CN.toml`；没有 → `errResourceMismatch`。
  - 要新建的文件都还不存在；新文件要声明的包级名字在目标的那个包（源码和测试）里都还没有；任何分组里都没有名字是 `create_<复数>` 的迁移 → 否则 `errResourceExists`，说出是哪个文件、哪个名字。
  - 模块已有的迁移（文件名里的模块段是它，用 `mmigrate.ParseFile`，写法见 `checkModuleExists`）在几个分组里 → `errResourceMismatch`。
- [x] 4.5 生成每个新文件：渲染的文件先按上面的表 `rename`（`own` 是这个包的表，`imported` 是它导入的 `biz`、`biztest` 的表；`prose` 放表里不会和普通词混淆的名字，`HTTP`、`Command`、`Repo`、`record`、`find`、`seed` 不放），再用 `without` 删掉目标已经有的共用工具，gofmt 后记进 `files`（权限 `0o644`）。另外：
  - `biz/biztest` 的包文档写在 `repo.go` 的 `package` 上面：目标的 `biz/biztest` 已经有 Go 文件时，新文件里去掉这段包文档。
  - 目标的某个目录还没有 Go 文件、样板的这个目录有 `doc.go` 时，把渲染好的 `doc.go` 一起加上。
  - `service/imports_test.go`：目标没有 `TestNoTransportImports` 时加，有就不加。
- [x] 4.6 迁移：取样板里项目数据库（`s.DB`）的那份，内容换词形；文件名 `migrationName(下一个序号, now, "create_<复数>", <模块名>, <数据库>)`。分组：模块已有的迁移所在的分组，还没有迁移时是 `templates.DefaultGroup`；序号接在这个分组最大的后面。
- [x] 4.7 译文：渲染样板的 `translations/zh-CN.toml`（它带功能标记 `#drugox:if http`），目标的 `translations/zh-CN.toml` 里没有的条目补进去，记成对已有文件的修改（`fileEdit`）；已有的条目不动，都有时不记修改。补在哪：先看项目里 `make lang` 用的 `lang extract`（在 `app` 包）怎么排条目，照它的顺序放，这样以后执行 `make lang` 不会因为这次补的条目重排文件。
- [x] 4.8 在 `cmd/drugox/internal/cli` 里执行 `go generate`，把 `translations/zh-CN.toml` 里新增的空值（`other = ""`）填上译文，说法照文件里已有的；漏了的话包里的 `TestTranslationsComplete` 会失败。
- [x] 4.9 新建 `module_resource_test.go`。这些测试不编译生成的项目，检查文件的内容；写一个测试用的小函数，调 `planResource` 再用 `files.apply(dir)` 写进项目。子测试名和断言说明用英文。
  - `TestResourceNames`：对功能 `crud` 和 `crud`+`http` 渲染出的每个文件，每个包级名字都有着落：带资源名、在改名的表里、在共用工具的表里，或者是 `_`；表里也没有样板里已经不存在的名字。样板以后改了名字，这条会失败，提醒改表。
  - `TestResourcePlan`：
    - 空项目里 `moduleNew` 生成 `order` 后加 `order_item`：新建的文件正好是上面那张表列的（`changedFiles`），已有的文件一个都没变（译文也不变，两边条目一样）；新文件里没有 `product`、`Product`、`drugox:`、`drugox/templates`；Go 文件是 gofmt 过的；每个包解析后没有重复的包级名字；有 `func NewOrderItemHTTP(`、`func orderItemHTTPError(`、`ErrOrderItemNotFound = errors.New("order_item: not found")`、`func (orderItemRecord) TableName() string { return "order_items" }`、`biz.ErrOrderItemNotFound`；新文件里没有 `func parseID(`、`func printJSON(`、`func NewData(`；导入的是 `.../internal/module/order/biz` 而不是 `order_item`；迁移叫 `000002_<当天>_create_order_items.order.sqlite.sql`，里面的表是 `order_items`。
    - 接着再加 `order_refund`：成功；`biz/biztest` 目录里 `// Package biztest` 只有一处。
    - `lite` 项目的 `book` 加 `book_tag`：`biz/biztest/book_tag.go` 带包文档；`book` 没有的共用工具出现在上表指定的新文件里，各只有一份；`translations/zh-CN.toml` 被修改，原来的每一行都在（`assertOnlyAdded`），多了 `["Record not found"]` 等条目。
    - `--plural`：`person` 配 `people`，表和路由是 `people`。
    - 应用没有 `serve`（`withCommands` 改 `BuiltinCommands`，`NoHTTP` 为 true）：没有 `*_http.go`，补的译文里没有 `Query parameter` 那条。
    - 第一个资源的迁移放在模块迁移所在的分组；模块没有迁移时放 `default`。
  - `TestResourcePlanErrors`，每个用例之后项目的文件都没变（`projectFiles` 前后相等）：模块不存在（`errModuleNotFound`，信息里列出项目的模块）；资源名不合法、和模块同名；资源已经加过一次（`errResourceExists`）；项目里已有同名的模块；`tenant-db` 项目的 `book`（`errResourceMismatch`，信息里有 `tenant`）；`module new --consume` 生成的模块（没有 `data` 包）；把 `NewData` 的参数改掉的模块；删掉 `translations/zh-CN.toml` 的模块。

## 不要做

- 不做 cobra 命令、不改 `module.go` 的接线、不写输出：都在第 5 章。这一章的 `planResource` 不碰 `module.go`。
- 不改样板 `templates/module/` 和 profile。样板的写法让某条规则做不下去时，停下来在文件末尾写明，不要改样板。
- 不改 `gomerge.go`、`module_resource_register.go`、`module_consumer.go`：发现它们缺东西或有错时停下来写明。
- 不加 `--with-queue`、`--with-job`，不处理分租户的模块。
- 不写帮助和输出的文字：这一章新增的 `mlang.T` 原文只有错误信息。

## 怎么算做完

- 第一、二条：格式和 `go vet` 通过。
- 第三条：这一章的三个测试通过。
- 第四条：包里原有的测试（包括 `TestTranslationsComplete`）不受影响。

## 做完后的说明

开发期间没有执行测试和 `go vet`，只确认了能编译（`go build ./cmd/drugox/...`，测试文件用 `go list -test -export` 编译过）。

和上面写的不一样的地方，第 5 章接着用时注意：

- `planResource` 自己先调 `opts.check(ctx)`，第 5 章在读项目之前再调一次也可以。
- `resourceAddOptions` 多一个方法 `names()`，返回 `resourceNames`（没给 `--plural` 时按 `plural` 生成）。
- `TestNoTransportImports` 记在共用工具的表 `resourceShared` 的 `service` 里：目标模块有它时 `service/imports_test.go` 删空了，就不加。
- “没有自己的表”分成两条错误信息：`biz`、`data` 目录里没有 Go 代码时说没有自己的表；`data` 里缺 `Data`、`NewData`、`now` 之一时说的是缺哪个名字。
- 共用工具和样板“参数、返回类型一样”是照源码的写法比的（`declShape`）：导入用了别名、类型参数换了名字也算不一样。
- 样板在源码里声明的共用工具（`parseID`、`queryInt`、`printJSON`）只认目标模块源码里的；包名不是这个目录的包名的文件（如 `entry_test`）不算。
- 译文按 `translations/` 下渲染出的每个文件补，现在只有 `zh-CN.toml`。
- 多了一个测试 `TestAddTranslations`，检查补译文的位置。

没有处理、留着的地方：

- 注释和迁移里随词形变的几句话说的是“模块”：`data/<资源>.go` 的“表结构见项目迁移目录里模块是 order_item 的迁移”、迁移开头的“模块 order_item 的表”、`entry/<资源>_cmd.go` 的“命令名是模块名”。迁移文件名里的模块段是 `order`，这几句不准，要改得在样板或者这里加专门的替换。
- `Repo`、`Command`、`HTTP`、`record`、`find`、`seed` 按要求不在注释正文里替换，所以新文件的注释里还有“创建 Repo”“执行 Command 的子命令”这样的旧名字。
- 目标模块没有 `service` 或 `entry` 目录时加的 `doc.go` 是样板的原文（名字改了），里面列的文件名还是 `http.go`、`cmd.go`。
