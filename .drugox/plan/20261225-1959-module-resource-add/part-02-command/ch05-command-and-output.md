---
id: ch05
title: 做成命令：接线、输出、--dry-run
part: 2
depends_on: [ch04]
status: done
touches:
  - cmd/drugox/internal/cli/module_resource.go
  - cmd/drugox/internal/cli/module_resource_test.go
  - cmd/drugox/internal/cli/module.go
  - cmd/drugox/internal/cli/cli.go
  - cmd/drugox/internal/cli/translations/**
verify:
  - 'test -z "$(gofmt -l cmd/drugox/internal/cli)"'
  - 'go vet ./cmd/drugox/...'
  - 'go test -count=1 -run "TestResourceAdd|TestResourcePlan|TestResourceNames|TestResourceRegistration" ./cmd/drugox/internal/cli/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
  - 'go build -o /dev/null ./cmd/drugox'
---

## 目标

`drugox module resource add <模块> <资源>` 能用了：检查、生成文件、把资源接进 `module.go`、打印做了什么和下一步；`--dry-run` 时什么都不改；中途写失败时撤销。帮助和输出有中文译文。

## 背景

- 第 4 章在 `module_resource.go` 做了 `resourceAddOptions`、`resourcePlan` 和 `planResource`：检查模块能不能加资源，算出要新建的文件、迁移和要补的译文（`resourcePlan.files` 是 `addPlan`），不碰 `module.go`。第 2 章在 `module_resource_register.go` 做了 `newResourceRegistration(f, names, http)`，它的 `add(e, modulePath, dir)` 在 `goEditor` 里加上接线的代码，定不了位置时返回原因；`lines()` 给出要手工加的代码。先读这两个文件的实际代码和第 2 章文件末尾的“结果”。
- 照着写的先例是 `module_consumer.go`：
  - `consumerAddCommand`：cobra 命令的写法，`Use`、`Short`、`Long`、`Example` 用 `mlang.T`，参数个数用 `clilang.ExactArgs`。
  - `runConsumerAdd`：`opts.check` → `readProject`（读 `go.mod` 和 `.drugox.yaml`）→ 没有数据库时的错误 → 版本不一致时的错误（`errVersionMismatch`，提示改用 `go tool drugox ...`）→ `recoverPending` → 算计划 → 不是 `--dry-run` 时 `p.files.applyOrUndo(root)` → 打印。
  - `planCode` 末尾注册消费组的那段：新建 `goEditor`，`add` 成功且 `e.result(modulePath)` 没出错时把 `module.go` 的修改记进 `edits`，否则记下原因、不动 `module.go`。
  - `printConsumerAdd`：`p.files.print(ctx, out, 标题, 新建的小标题, 修改的小标题)`，没能注册时打印原因和 `lines`，最后是“下一步”。
- `module_new.go` 的 `printModule` 有可以直接沿用的原文（同一句原文不用再翻译）：`Created migration files:`、`Next steps:`、`make init      # apply the new migration`、试运行和 `curl` 的那两行、最后一行改字段的提示。`module_new.go` 里判断应用有没有 `serve` 的写法是 `projectCommands(root)`（`builtins.go`）。
- 命令挂在哪：`module.go` 的 `moduleCommand` 现在 `AddCommand(moduleNewCommand, moduleConsumerCommand)`；`cli.go` 的包文档第一行和根命令的 `Long` 里列着所有命令。
- 改了显示给用户的文字后，在 `cmd/drugox/internal/cli` 里执行 `go generate`，再把 `translations/zh-CN.toml` 里新增的空值（`other = ""`）填上译文；漏翻或有多余条目时 `TestTranslationsComplete` 失败。第 4 章已经做过一次，这一章接着做。

## 步骤

- [x] 5.1 命令：在 `module_resource.go` 加 `moduleResourceCommand`（`resource`，不带子命令时打印帮助）和 `resourceAddCommand`（`add <module> <resource>`，两个位置参数），参数 `--plural`、`--dry-run`；在 `module.go` 挂上，改 `moduleCommand` 的注释。
- [x] 5.2 `runResourceAdd(ctx, out, root, opts, version, now)`，顺序照 `runConsumerAdd`：
  - 检查名字；读项目；项目没有数据库（`!s.hasDB()`）→ 包装 `errNoDatabase` 的错误，说这个项目不能加，要用带数据库的 profile 生成项目。
  - 版本不一致 → 包装 `errVersionMismatch`，提示 `go tool drugox module resource add <模块> <资源>`。
  - `opts.NoHTTP` 按 `projectCommands` 有没有 `serve`。
  - `recoverPending`，再 `planResource`。
  - 接线：解析模块的 `module.go`，`newResourceRegistration` + `add` + `result`；成功就把修改加进 `p.files.edits`，失败就记下原因和 `lines()`，`module.go` 不动。在 `resourcePlan` 上加相应的字段（`registered`、`registerErr`、`register`）。
  - `--dry-run`：只打印。否则 `p.files.applyOrUndo(root)`，再打印。
- [x] 5.3 输出（英文原文，都用 `mlang.T`；`--dry-run` 时把过去式换成 `Would ...`，不打印“下一步”）：

  ```
  Added resource order_item to module order
  Created files:
    internal/module/order/biz/order_item.go
    ...
    migrations/default/000002_20261225_create_order_items.order.sqlite.sql
  Changed files:
    internal/module/order/module.go
  ```

  - 没能接进 `module.go` 时，多一段：`Could not add the resource to <module.go> (<原因>); its commands and routes do not work until you add these there:`，后面缩进两格打印 `lines()`。
  - “下一步”：有要手工做的时先是 `make the changes listed above by hand`；然后 `make init      # apply the new migration`、`go test ./internal/module/order/...`、`go run ./cmd/app order_item create --name test`、生成了 HTTP 接口时的 `curl 'localhost:8080/order_items?page=1&size=20'` 那一行、改字段的提示（迁移用 `drugox migrate new order <name>` 加，模块段是模块名）；最后一行提醒：资源和这个模块关系不大时，用 `drugox module new` 建一个新模块更简单。
- [x] 5.4 帮助 `Long`（英文）写清楚：在项目根目录执行；它加了什么（四层的文件、测试、迁移、译文，`module.go` 的四处）；只加不改，名字已经有时什么都不改；名字的规则（和已有代码重名的带上资源名，共用的工具不重复）；`module.go` 不是通常的写法时打印要加的代码；不能加的模块（分租户的、没有自己的表的）；`--plural`、`--dry-run`；应用没有 `serve` 时不生成 HTTP 接口；资源和模块关系不大时用 `module new`。`Example` 给两三条。
- [x] 5.5 `cli.go`：包文档第一行的命令列表和根命令 `Long` 的列表各加上 `module resource add`，格式照 `module consumer add` 那一行。
- [x] 5.6 在 `cmd/drugox/internal/cli` 里执行 `go generate`，把 `translations/zh-CN.toml` 里新增的空值填上译文。译文的说法照文件里已有的（“模块”“资源”“迁移”“下一步”）。
- [x] 5.7 在 `module_resource_test.go` 加测试（写一个 `resourceAdd(t, dir, opts)`，照 `consumerAdd`；测试固定用英语）：
  - `TestResourceAdd`：空项目里 `moduleNew` 生成 `order` 后加 `order_item`。`changedFiles` 是第 4 章那些新文件加 `~internal/module/order/module.go`；`module.go` 原来的每一行都在（`assertOnlyAdded`），有 `var orderItemSvc *service.OrderItemService`、`entry.NewOrderItemHTTP(orderItemSvc).Routes(r)`、`entry.OrderItemCommand(`；`cmd/app/main.go`、`config/config.yaml` 没变；输出里有标题、迁移文件名、`make init`、`go run ./cmd/app order_item create --name test`，没有 `by hand`。再加 `order_refund` 也成功。
  - `TestResourceAddManualRegistration`：先把 `module.go` 的 `Boot` 改成不是函数字面量再加资源。新文件照样生成，`module.go` 没变，输出里有 `Could not add the resource to internal/module/order/module.go (`、要加的四行代码和 `make the changes listed above by hand`。
  - `TestResourceAddDryRun`：项目的文件前后完全一样（`projectFiles`），输出以 `Would add resource order_item to module order` 开头，列出会新建和会修改的文件，没有 `Next steps`。
  - `TestResourceAddErrors`：`hello` 项目（`errNoDatabase`）；版本不一致（传 `v0.2.0`，项目依赖别的版本，`errVersionMismatch`，信息里有 `go tool drugox module resource add order order_item`，写法见 `TestConsumerAddErrors`）；第 4 章的几种错误经过命令入口时项目的文件不变。
  - `TestResourceAddCommand`（用 `new_test.go` 的 `run` 走根命令）：参数个数不对时报错；`drugox module resource` 不带子命令打印帮助；`drugox module resource add --help` 里有 `--plural`、`--dry-run`。
  - 写失败时撤销：仿照包里已有的同类测试（看 `module_new_unix_test.go`、`migration_io_unix_test.go` 怎么造写失败），让其中一个文件写不进去，命令返回错误后项目里没有留下新文件，`module.go` 是原样。平台限制照已有测试的写法处理。

## 不要做

- 不改 `planResource` 的检查规则和改名的表；发现第 4 章的结果有问题时，在这一章的范围内能修的就修（同一个文件），并在文件末尾写明改了什么。
- 不改 `module_resource_register.go`、`gomerge.go`、`module_consumer.go`：有问题时停下来写明。
- 不加 `--with-queue`、`--with-job`、`--no-register`、`--no-save-config`：这个命令不改配置，接不进 `module.go` 时本来就只打印。
- 不改文档（第 7、8 章）和端到端测试（第 6 章）。

## 怎么算做完

- 第一、二条：格式和 `go vet` 通过。
- 第三条：这个命令的全部测试通过。
- 第四条：包里所有测试通过，包括 `TestTranslationsComplete`（译文没有漏的和多余的）。
- 第五条：`drugox` 能编译。
- 另外手工看一眼：`go run ./cmd/drugox module resource add --help` 和 `DRUGOX_LANG=zh-CN go run ./cmd/drugox module resource add --help` 的帮助读起来通顺。

## 做完后的说明

2026-12-25 做完代码、译文和测试。按要求开发期间没有执行 `verify` 里的 `go vet`、`go test`；执行过的只有 `gofmt -l cmd/drugox/internal/cli`（无输出）、`go build ./cmd/drugox/...`（通过）、`go list -test -export ./cmd/drugox/internal/cli/`（测试文件能编译）、`go generate`（最后一次是 `Added:0 Kept:284 Obsolete:0 Pruned:0`），并在临时目录里真的执行了命令（见下面的输出）。

**命令**

```text
drugox module resource add <module> <resource> [--plural <复数>] [--dry-run]
drugox module resource          # 不带子命令时打印帮助
```

- `runResourceAdd(ctx, out, root, opts, version, now)` 的顺序：`opts.check` → `readProject` → 没有数据库（`errNoDatabase`）→ 版本不一致（`errVersionMismatch`）→ `opts.NoHTTP` 按 `projectCommands` → `recoverPending` → `planResource` → `p.planRegistration(root, modulePath)` → 不是 `--dry-run` 时 `p.files.applyOrUndo(root)` → `printResourceAdd`。
- `resourcePlan` 多了 `registered`、`registerErr`、`register` 三个字段；`planRegistration` 把 `module.go` 的修改接在 `p.files.edits` 的最后（译文的修改在它前面）。
- 新加的英文原文（都有中文译文）：
  - `Manage the resources of a module`、`Add a table with create, read, update and delete to an existing module`、`<resource>`、帮助 `Long`。
  - `plural of the resource, used in the table name and the routes (generated by English rules by default, e.g. category → categories)`；`--dry-run` 的说明沿用 `change nothing: print the files that would be created and changed`。
  - `Added resource {{.Resource}} to module {{.Name}}`、`Would add resource {{.Resource}} to module {{.Name}}`。
  - `Could not add the resource to {{.File}} ({{.Err}}); its commands and routes do not work until you add these there:`，应用没有 `serve` 时是 `...; its commands do not work until you add these there:`。
  - `a resource that has little to do with module {{.Name}} is simpler to keep in a module of its own: generate that with drugox module new`。
  - 错误：`this project has no database ({{.File}} says db: none), and a resource is a table with its code, so none can be added; to have resources, generate a project with drugox new --profile empty or another profile that has a database`；`this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox module resource add {{.Name}} {{.Resource}} in the project to use the project's version`。
  - 根命令 `Long` 多两行：`drugox module resource add <module> <resource>` / `add a table with create, read, update and delete to an existing module`。
  - 沿用已有的原文：`Created files:`、`Changed files:`、`Would create files:`、`Would change files:`、`Next steps:`、`make the changes listed above by hand`、`apply the new migration`、`curl` 那一行的说明、改字段的提示（`{{.Name}}` 传的是模块名）。

**实际执行的输出**

用这一章的代码构建的 `drugox`（`DRUGOX_LANG=en`），在临时目录里 `drugox new shop --mod-path example.com/shop --replace <仓库>`，进去 `drugox module new order`，再执行下面的命令。

`drugox module resource add order order_item --dry-run`（项目的文件不变）：

```text
Would add resource order_item to module order
Would create files:
  internal/module/order/biz/order_item.go
  internal/module/order/biz/order_item_test.go
  internal/module/order/biz/biztest/order_item.go
  internal/module/order/biz/biztest/order_item_test.go
  internal/module/order/data/order_item.go
  internal/module/order/data/order_item_test.go
  internal/module/order/service/order_item.go
  internal/module/order/service/order_item_test.go
  internal/module/order/entry/order_item_http.go
  internal/module/order/entry/order_item_http_test.go
  internal/module/order/entry/order_item_cmd.go
  internal/module/order/entry/order_item_cmd_test.go
  migrations/default/000002_20261225_create_order_items.order.sqlite.sql
Would change files:
  internal/module/order/module.go
```

`drugox module resource add order order_item`：

```text
Added resource order_item to module order
Created files:
  internal/module/order/biz/order_item.go
  internal/module/order/biz/order_item_test.go
  internal/module/order/biz/biztest/order_item.go
  internal/module/order/biz/biztest/order_item_test.go
  internal/module/order/data/order_item.go
  internal/module/order/data/order_item_test.go
  internal/module/order/service/order_item.go
  internal/module/order/service/order_item_test.go
  internal/module/order/entry/order_item_http.go
  internal/module/order/entry/order_item_http_test.go
  internal/module/order/entry/order_item_cmd.go
  internal/module/order/entry/order_item_cmd_test.go
  migrations/default/000002_20261225_create_order_items.order.sqlite.sql
Changed files:
  internal/module/order/module.go

Next steps:
  make init      # apply the new migration
  go test ./internal/module/order/...
  go run ./cmd/app order_item create --name test
  curl 'localhost:8080/order_items?page=1&size=20'   # with make run in another terminal; the list pages with page (from 1) and size (default 20, at most 100)
  then change the fields in biz, data, service and the migration; once the migration is applied, add new ones with drugox migrate new order <name>
  a resource that has little to do with module order is simpler to keep in a module of its own: generate that with drugox module new
```

`module.go` 的改动（`diff` 旧 新）：

```text
46a47
> 	var orderItemSvc *service.OrderItemService
58a60
> 			orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo(d)))
61c63,66
< 		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
---
> 		Routes: func(r chi.Router, _ *app.App) {
> 			entry.NewHTTP(svc).Routes(r)
> 			entry.NewOrderItemHTTP(orderItemSvc).Routes(r)
> 		},
64c69,72
< 			return []*cobra.Command{entry.Command(lctx, func() *service.OrderService { return svc })}
---
> 			return []*cobra.Command{
> 				entry.Command(lctx, func() *service.OrderService { return svc }),
> 				entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),
> 			}
```

中文（`DRUGOX_LANG=zh-CN`）的开头和结尾：

```text
已给模块 order 加上资源 order_item
新建的文件：
  internal/module/order/biz/order_item.go
  ...
修改的文件：
  internal/module/order/module.go

下一步：
  make init      # 执行新的迁移
  go test ./internal/module/order/...
  go run ./cmd/app order_item create --name test
  curl 'localhost:8080/order_items?page=1&size=20'   # 在另一个终端运行 make run 时；列表用 page（从 1 开始）和 size（默认 20，最多 100）分页
  然后修改 biz、data、service 和迁移里的字段；迁移执行过之后，用 drugox migrate new order <名字> 新增迁移
  和模块 order 关系不大的资源，单独放一个模块更简单：用 drugox module new 生成
```

接不进 `module.go` 的情况：另一份同样的项目里，先把 `Boot` 的函数字面量挪成一个函数（`Boot: boot(&svc),`），再执行 `drugox module resource add order order_item`。新文件照样生成，`module.go` 一个字节都没变，没有 `Changed files:` 一段：

```text
Added resource order_item to module order
Created files:
  internal/module/order/biz/order_item.go
  ...（同上 13 个文件）
  migrations/default/000002_20261225_create_order_items.order.sqlite.sql
Could not add the resource to internal/module/order/module.go (Boot is not a function literal); its commands and routes do not work until you add these there:
  in Module, after the service variables:
    var orderItemSvc *service.OrderItemService
  in Boot, before the final return nil:
    orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo(data.NewData(a.DB.MustDefault()))))
  in Routes:
    entry.NewOrderItemHTTP(orderItemSvc).Routes(r)
  in the list that Commands returns:
    entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),

Next steps:
  make the changes listed above by hand
  make init      # apply the new migration
  go test ./internal/module/order/...
  go run ./cmd/app order_item create --name test
  curl 'localhost:8080/order_items?page=1&size=20'   # with make run in another terminal; the list pages with page (from 1) and size (default 20, at most 100)
  then change the fields in biz, data, service and the migration; once the migration is applied, add new ones with drugox migrate new order <name>
  a resource that has little to do with module order is simpler to keep in a module of its own: generate that with drugox module new
```

`--dry-run` 时同样打印 `Could not add ...` 和要加的代码，到这里为止，没有“下一步”。

别的试过的（都在临时目录）：

- 上面的项目加了 `order_item` 之后 `go build ./...`、`go vet ./...` 通过；再加 `order_refund` 也成功，`go build ./...` 通过；同一个资源再加一次报 `internal/module/order/biz/order_item.go already exists: ...`，退出码 1。接不进 `module.go` 的那个项目加完后 `go build ./...` 也通过（新代码没人用，但能编译）。
- `--profile lite` 的 `book` 加 `book_tag`：修改的文件是 `internal/module/book/translations/zh-CN.toml` 和 `internal/module/book/module.go`，`go mod tidy` 后 `go build ./...` 通过。
- `--commands migrate`（应用没有 `serve`）的项目：没有 `_http` 文件，`module.go` 只加三处，“下一步”里没有 `curl`，`go build ./...` 通过。
- `--profile tenant-db` 的 `book`、`--profile hello`：分别报分租户和没有数据库的错误，退出码 1。
- 没有执行生成项目的测试、迁移和接口，留给第 6 章的端到端测试。

**顺手修的第 4 章的三句注释**

- `fixResourceWording`（`module_resource.go`，`planResource` 渲染完样板就调）：`data/<资源>.go` 的“模块是 order_item 的迁移”改成“模块是 order 的迁移”，`entry/<资源>_cmd.go` 的“命令名是模块名”改成“命令名是资源名”。
- `planMigrations`：迁移开头的“模块 order_item 的表”改成“模块 order 的表”。
- 都用 `replaceOnce`：样板的原文找不到或者有几处时返回错误（`data/product.go: sample module product has 0 of "...", want 1` 这样）。测试在 `TestResourcePlan` 的 `a generated module` 和 `TestResourcePlanWording`。

**和上面写的不一样的地方**

- 打印 `lines()` 时说明缩进两格、代码缩进四格（步骤 5.3 写的是都缩进两格）：说明和代码分得开。认说明的办法是那一行以冒号结尾（`lines()` 的约定）。说明没有翻译，原样打印。
- “没能接进 `module.go`”的那句有两个原文：应用没有 `serve` 时不说 routes。
- `TestResourceAdd` 里第一次加资源时 `module.go` 用 `assertTokensKept`（按记号比）而不是 `assertOnlyAdded`：`module new` 生成的 `Routes` 函数体和 `Commands` 的列表写在一行，加了内容要拆成多行，原来的那两行不在了（第 2 章已经说明）。再加 `order_refund` 时用 `assertOnlyAdded`。
- 第 4 章的测试工具 `resourceAdd`（只调 `planResource` 再 `apply`）改名 `applyResourcePlan`，`TestResourcePlan`、`TestResourcePlanErrors` 跟着改；`resourceAdd` 现在走命令入口 `runResourceAdd`，返回输出。
- 写失败时撤销的测试 `TestResourceAddRollsBack` 写在 `module_resource_test.go` 里（`touches` 没有 `_unix_test.go`），Windows 和 root 用 `runtime.GOOS`、`os.Geteuid` 跳过，同 `new_test.go` 的 `readOnlyDir`。两种情况：迁移目录不可写（建到迁移时失败）、模块目录不可写（改 `module.go` 时失败）。
- 多了几个测试：`TestResourcePlanWording`、`TestResourceAdd` 的 `an example module`、`plural`、`an app without serve`，`TestResourceAddManualRegistration` 的 `dry run`、`package name taken`，`TestResourceAddCommand` 里的一条中文输出。
- 提醒“关系不大的资源另建模块”的最后一行没有写 `drugox module new <资源名>`：资源这时已经加进模块了，照着再执行一次会重名。

**留着的地方**

- `module.go` 有语法错误时命令直接报解析错误（带文件名和行号），什么都不改，不当作“定不了位置”。
- 包名被别的导入占用时，原因是 `goEditor.result` 给的，自己带着文件名，输出里文件名出现两次：`Could not add the resource to internal/module/order/module.go (internal/module/order/module.go: package name biz is already used by the import of ...)`。要去掉得改 `gomerge.go`，这一章不能动。
- 命令不检查 `config/config.yaml`（`module new` 用 `checkModuleConfig` 检查数据库分组 `default`）：它不改配置，目标模块本来就用着默认库。
- 带 `--plural` 时没有像 `module new` 那样多打印一行 `the routes use the plural: /...`，`curl` 那一行里已经是复数。
- 第 4 章留下的另外两条没有动：新文件注释正文里的 `Repo`、`Command`、`HTTP`、`record`、`find`、`seed` 还是旧名字；目标模块没有 `service` 或 `entry` 目录时加的 `doc.go` 里列的文件名还是 `http.go`、`cmd.go`。
- 帮助里说的是 `translations/zh-CN.toml`：样板现在只有这一个翻译文件，以后加了别的语言这里要跟着改。
