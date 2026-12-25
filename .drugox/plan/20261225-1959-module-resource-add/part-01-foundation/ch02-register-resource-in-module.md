---
id: ch02
title: 把新资源接进模块的 module.go
part: 1
depends_on: []
status: done
touches:
  - cmd/drugox/internal/cli/module_resource_register.go
  - cmd/drugox/internal/cli/module_resource_register_test.go
verify:
  - 'test -z "$(gofmt -l cmd/drugox/internal/cli)"'
  - 'go vet ./cmd/drugox/...'
  - 'go test -count=1 -run "TestResourceRegistration" ./cmd/drugox/internal/cli/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
---

## 目标

有一个函数，给它已有模块的 `module.go` 和新资源的名字，它在四个位置插入代码，把新资源接进模块；定不了位置时返回原因，并能给出要手工加的几行。这是 `drugox module resource add` 里唯一没验证过的部分，所以先单独做出来、拿真实的 `module.go` 测。

这一章只做这个函数和测试，不做命令。

## 背景

- `drugox module resource add order order_item` 会在模块 `order` 里生成资源 `order_item` 的四层代码（第 4 章做），其中 `service` 有 `OrderItemService`、`NewOrderItemService(uc)`，`biz` 有 `NewOrderItemUsecase(repo)`，`data` 有 `NewOrderItemRepo(d *Data)`，`entry` 有 `NewOrderItemHTTP(svc)`（它有方法 `Routes(r chi.Router)`）和 `OrderItemCommand(lctx, func() *service.OrderItemService)`。这一章要把它们接进 `module.go`。
- `module new` 生成的 `module.go` 是这个样子（样板 `templates/module/internal/module/product/module.go`，功能标记处理之后）：

  ```go
  func Module() app.Module {
      tr, _ := fs.Sub(translations, "translations")
      var svc *service.OrderService
      return app.Module{
          Name: "order",
          ...
          Boot: func(_ context.Context, a *app.App) error {
              ...
              d := data.NewData(a.DB.MustDefault())
              uc := biz.NewOrderUsecase(data.NewOrderRepo(d))
              svc = service.NewOrderService(uc)
              return nil
          },
          Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
          Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
              return []*cobra.Command{entry.Command(lctx, func() *service.OrderService { return svc })}
          },
      }
  }
  ```

- 要加的四处（2026-12-25 在临时项目里按这四处手工改过，编译、测试、运行都通过）：

  ```go
  var orderItemSvc *service.OrderItemService
  orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo(d)))
  entry.NewOrderItemHTTP(orderItemSvc).Routes(r)
  entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),
  ```

- 先例是 `module_consumer.go` 里注册消费组的 `consumerRegistration`（`newConsumerRegistration`、`lines`、`add`），先读它。可以直接用的工具：`moduleLiteral`（找唯一的 `app.Module{...}` 和它所在的函数）、`serviceVars`、`serviceType`、`appendElement`（往字面量末尾加一个元素）在 `module_consumer.go`；`keyValue`、`isAppSelector` 在 `builtins.go`；`goFile`、`goEditor`（`insert` 的第三个参数起是用到的导入路径，`result` 会补导入并格式化）在 `gomerge.go`；`camel`、`lowerCamel`、`forms` 在 `rename.go`；`appImport` 在 `register.go`。
- 别的模块的 `module.go` 写法不一样，测试里要用到：
  - `lite` 的 `book`：`Boot` 里没有 `data.NewData`，是 `uc, err := NewUsecase(a)`，`Data` 在 `NewUsecase` 里建。
  - `saas` 的 `tenants`：两个 service 写在 `var ( ... )` 块里，`Boot` 里有 `d := data.NewData(a.DB.MustDefault())`。
  - `saas` 的 `goods`：没有 service 变量（是 `h *entry.HTTP`），`Routes` 里先 `r.Use(requireLogin)`，没有 `Commands`。
- 第 3 章同时在改 `module_consumer.go`，它不会改上面这些工具的签名；这一章只读不改那个文件。

## 步骤

- [x] 2.1 读 `module_consumer.go` 的 `consumerRegistration` 一段、`gomerge.go`、`builtins.go` 的 `keyValue`。
- [x] 2.2 新建 `module_resource_register.go`，定义名字和注册（形状可以调整，第 4、5 章按这个用）：

  ```go
  // resourceNames 是要加的资源和它所在的模块的名字。
  type resourceNames struct {
      module string // 模块名，如 order
      forms         // 资源的单复数，如 order_item、order_items
  }

  // newResourceRegistration 算出把资源 n 接进模块的 module.go（文件 f）要加的代码；http 为 false 时不接 HTTP 接口。
  func newResourceRegistration(f *goFile, n resourceNames, http bool) *resourceRegistration

  // lines 返回要加进 module.go 的代码和各自加在哪，一行一个元素，手工加时照着做。
  func (r *resourceRegistration) lines() []string

  // add 在 e 里加上这些代码。module.go 不是能自动加的写法时返回错误说明原因，这时 e 不能再用。
  func (r *resourceRegistration) add(e *goEditor, modulePath, dir string) error
  ```

  `dir` 是模块目录（如 `internal/module/order`），`biz`、`data`、`service`、`entry` 的导入路径是 `modulePath + "/" + dir + "/<包>"`。
- [x] 2.3 四个位置的规则。有一处定不了就整个返回错误，一处都不加（调用方丢掉这个 `goEditor`）：
  1. **service 变量**：名字是 `<资源小驼峰>Svc`。这个名字在 `Module` 函数里已经出现过时返回错误。放在函数体最外层最后一个声明 `*service.XxxService` 变量的 `var` 语句后面，另起一条 `var` 语句（原来是 `var ( ... )` 块也一样，不往块里加）；没有这样的变量时放在包含 `app.Module{...}` 的那条最外层语句前面。
  2. **Boot**：`Boot` 的值要是函数字面量，函数体最后一条语句是 `return nil`，赋值那一行插在它前面。`*data.Data` 从哪来：`Boot` 函数体最外层有 `x := data.NewData(...)`（`data` 是本模块的 `data` 包）时用 `x`；没有时，`Boot` 的第二个参数有名字（如 `a`）就写 `data.NewData(a.DB.MustDefault())`；都不行返回错误。
  3. **Routes**（`http` 为 true 时）：有 `Routes` 且是函数字面量、第一个参数有名字时，在函数体末尾加一条语句（原来写在一行的函数体格式化后变成多行）。没有 `Routes` 时，在 `app.Module{...}` 末尾加字段 `Routes: func(r chi.Router, _ *app.App) { entry.NewOrderItemHTTP(orderItemSvc).Routes(r) }`。别的写法返回错误。
  4. **Commands**：有 `Commands` 且是函数字面量、第一个参数有名字、函数体最外层有一条 `return` 返回列表字面量时，用 `appendElement` 加一项；列表原来和左花括号写在一行时，让结果变成每个元素一行（见下面的期望输出）。没有 `Commands` 时，在 `app.Module{...}` 末尾加整个字段。别的写法返回错误。
  - 用到的包名（`service`、`biz`、`data`、`entry`、`app`、`chi`、`cobra`、`context`）交给 `goEditor` 补导入；文件里这个包名已经被别的路径占用时 `result` 会报错，调用方当作定不了位置处理。
  - 错误信息用英文、小写开头，说清是哪一处，如 `Boot is not a function literal`、`orderItemSvc is already used in Module`。
- [x] 2.4 `lines()`：给出四处的代码，每处前面一行英文说明加在哪（如 `in Module, after the service variables:`），`http` 为 false 时没有 Routes 那处。定不出 `*data.Data` 的变量时用 `data.NewData(a.DB.MustDefault())`。
- [x] 2.5 新建 `module_resource_register_test.go`，测试 `TestResourceRegistration`。用 `newProject`、`moduleNew`、`readText`（`new_test.go`、`module_new_test.go`）拿真实的 `module.go`，`parseGoFile` 解析，`add` 之后取 `e.result(modulePath)`。每个用例都检查：结果能解析、是 gofmt 过的、原来的每一行都还在（`module_consumer_test.go` 的 `assertOnlyAdded`）。用例：
  - **`module new` 生成的 `order`**（空项目里 `moduleNew` 生成）：结果里有下面这几段，文字要一样。

    ```go
    	var svc *service.OrderService
    	var orderItemSvc *service.OrderItemService
    ```

    ```go
    			svc = service.NewOrderService(uc)
    			orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo(d)))
    			return nil
    ```

    ```go
    		Routes: func(r chi.Router, _ *app.App) {
    			entry.NewHTTP(svc).Routes(r)
    			entry.NewOrderItemHTTP(orderItemSvc).Routes(r)
    		},
    ```

    ```go
    			return []*cobra.Command{
    				entry.Command(lctx, func() *service.OrderService { return svc }),
    				entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),
    			}
    ```

  - **再加一个资源**：在上一个结果上再接 `order_refund`，新变量在 `orderItemSvc` 后面，`Routes`、`Commands` 各多一行，前一个资源的行不变。
  - **`http` 为 false**：`Routes` 不变，另外三处有。
  - **`lite` 的 `book`**（`newProject(t, "--profile", "lite")`）：`Boot` 里是 `data.NewData(a.DB.MustDefault())`。
  - **`saas` 的 `tenants`**（`newProject(t, "--profile", "saas")`）：新变量是 `var ( ... )` 块后面单独的一条 `var`，`Boot` 里用已有的 `d`。
  - **`saas` 的 `goods`**：没有 service 变量和 `Commands` 也能加：新变量在 `return app.Module{` 前面，`Routes` 里新的一行在 `h.Routes(r)` 后面，`app.Module{...}` 末尾多一个 `Commands` 字段。（命令会因为它分租户而拒绝它，那是第 4 章的事；这里只测接线。）
  - **定不了位置**：把 `Boot` 改成不是函数字面量（如 `Boot: boot`）、把变量名占掉、把 `Commands` 改成不返回列表字面量，各返回说明原因的错误；`lines()` 的输出里有四处代码。
  - **样板没变**：`module new` 生成的 `module.go` 里有 `svc = service.NewOrderService(uc)`、`entry.NewHTTP(svc).Routes(r)`、`entry.Command(lctx, func() *service.OrderService { return svc })` 这三段。样板改了写法时这条先失败，提醒回来改这一章的代码。

## 不要做

- 不做命令、不写文件到项目里：这一章的函数只算出 `module.go` 的新内容。
- 不改 `module_consumer.go`、`gomerge.go`、`builtins.go`（第 1、3 章在改其中两个）。需要的工具缺了时，在自己的文件里写。
- 不判断模块能不能加资源（分租户、没有 `data` 包等），那是第 4 章的检查。
- 不改样板和示例模块的 `module.go`。

## 怎么算做完

- 第一、二条：格式和 `go vet` 通过。
- 第三条：这一章的测试通过，四种真实的 `module.go` 都能自动接上，定不了位置的三种情况都返回原因。
- 第四条：包里原有的测试不受影响。
- 做完后在文件末尾的“结果”里写一句：哪些写法能自动加、哪些只能手工加。第 5、7、8 章写帮助和文档时要用。

## 结果

2026-12-25 做完代码和测试。按要求开发期间没有执行 `verify` 里的命令（`go vet`、`go test`）；只执行了 `gofmt -l`（无输出）和 `go build ./cmd/drugox/...`（通过），测试文件没有编译过，等统一验证。

**最终的签名**（和步骤 2.2 写的一样，没有调整）

```go
type resourceNames struct {
	module string // 模块名，如 order
	forms         // 资源的单复数
}

func newResourceRegistration(f *goFile, n resourceNames, http bool) *resourceRegistration
func (r *resourceRegistration) lines() []string
func (r *resourceRegistration) add(e *goEditor, modulePath, dir string) error
```

- `newResourceRegistration` 的 `f` 要用相对项目根目录的名字解析（如 `parseGoFile("internal/module/order/module.go", src)`）：`lines()` 靠它认出模块自己的 `service`、`data` 包（这时不知道项目的 module 路径，按导入路径以 `/<模块目录>/service`、`/<模块目录>/data` 结尾来认）。名字不对时 `lines()` 仍给出四处代码，只是 `*data.Data` 一律写成 `data.NewData(a.DB.MustDefault())`、变量的位置说成 `before app.Module{...}`。`add` 用传进来的 `modulePath`、`dir` 认，不受影响。
- `add` 的 `e` 要是同一个文件的 `goEditor`。`add` 返回错误后 `e` 不能再用；`add` 成功后还要看 `e.result(modulePath)` 的错误：要用的包名（`service`、`biz`、`data`、`entry`、`app`、`cobra`、`context`）被别的导入占用时是它报错，也当作定不了位置。
- `lines()` 每处两行起：先是一行以冒号结尾的英文说明，再是代码。模块有 `Routes`、`Commands` 时共 8 行（`http` 为 false 时 6 行）：

  ```text
  in Module, after the service variables:
  var orderItemSvc *service.OrderItemService
  in Boot, before the final return nil:
  orderItemSvc = service.NewOrderItemService(biz.NewOrderItemUsecase(data.NewOrderItemRepo(d)))
  in Routes:
  entry.NewOrderItemHTTP(orderItemSvc).Routes(r)
  in the list that Commands returns:
  entry.OrderItemCommand(lctx, func() *service.OrderItemService { return orderItemSvc }),
  ```

  模块没有 service 变量时第一行是 `in Module, before app.Module{...}:`；没有 `Routes` 或 `Commands` 时那一处的说明是 `in app.Module{...}:`，代码是整个字段（`Commands` 字段占三行）。说明这几行没有用 `mlang.T`（这一章不能动译文文件），第 5 章要翻译时再改。

**能自动加的写法**

- `module.go` 里正好有一个 `app.Module{...}`，新变量的名字 `<资源小驼峰>Svc` 在它所在的函数里没出现过。
- service 变量：函数最外层有声明 `*service.XxxService` 的 `var`（单条或 `var ( ... )` 块）时，接在最后一条后面另起一条 `var`；没有时放在 `app.Module{...}` 那条语句前面。
- `Boot`：是函数字面量，最后一条语句是 `return nil`。`*data.Data` 用 `Boot` 最外层 `x := data.NewData(...)` 的 `x`；没有时用第二个参数的名字写 `data.NewData(a.DB.MustDefault())`。
- `Routes`：是函数字面量、第一个参数有名字时加在函数体末尾（用那个参数名；写在一行的函数体变成多行）；模块没有 `Routes` 时加整个字段。
- `Commands`：是函数字面量、第一个参数有名字、函数体最外层 `return` 一个列表字面量时加在列表末尾（列表和左花括号写在一行时拆成每个元素一行）；模块没有 `Commands` 时加整个字段。
- 用真实的 `module.go` 写了测试的：`module new` 生成的（连加两个资源、不接 HTTP）、`lite` 的 `book`、`saas` 的 `tenants` 和 `goods`。

**只能手工加的写法**（`add` 或 `result` 返回的原因）

- `there is not exactly one app.Module{...}`：没有，或者有几个。
- `<变量名> is already used in <函数名>`：变量名被占，包括同一个资源已经接过。
- `app.Module has no Boot`、`Boot is not a function literal`（如 `Boot: boot`）、`Boot does not end with return nil`（如最后是 `return err`、`return check()`）、`Boot has no variable that holds data.NewData(...), and its *app.App parameter has no name`。
- `Routes is not a function literal`、`the first parameter of Routes has no name`（参数没写名字或者是 `_`）。
- `Commands is not a function literal`、`the first parameter of Commands has no name`、`Commands does not return a list literal`（如先拼好切片再返回）。
- `the last element of the list has no comma after it`：列表或 `app.Module{...}` 的最后一个元素后面没有逗号却有行尾注释（`appendElement` 报的）。
- `package name ... is already used by the import of ...`：包名被别的导入占用（`e.result` 报的）。

**和任务文件不一样的地方**

- 测试没有对每个用例都用 `assertOnlyAdded`：它按行比，而 2.3 要求把写在一行的 `Routes` 函数体和 `Commands` 列表拆成多行，原来的那两行必然不在了。测试文件里另写了按记号比的 `assertTokensKept`（原来的每个记号和注释按顺序都在），每个用例都用；没有拆行的用例（再加一个资源、`goods`）同时用 `assertOnlyAdded`。
- 模块没有 `Boot` 字段时返回 `app.Module has no Boot`，不替它加一个：2.3 没写这种情况。
