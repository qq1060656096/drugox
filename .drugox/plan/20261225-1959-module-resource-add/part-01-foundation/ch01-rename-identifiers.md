---
id: ch01
title: 给 Go 源码加按标识符改名的工具
part: 1
depends_on: []
status: done
touches:
  - cmd/drugox/internal/cli/gomerge.go
  - cmd/drugox/internal/cli/gomerge_test.go
verify:
  - 'test -z "$(gofmt -l cmd/drugox/internal/cli)"'
  - 'go vet ./cmd/drugox/...'
  - 'go test -count=1 -run "TestRenameIdents|TestWithoutDecls" ./cmd/drugox/internal/cli/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
---

## 目标

`cmd/drugox/internal/cli/gomerge.go` 多两个工具，给后面的 `drugox module resource add` 用：

- 把一个 Go 文件里指定的包级名字换成新名字（声明、引用、别的包里的引用、注释）。
- 从一个 Go 文件里删掉指定的包级声明，连同因此用不到的导入。

这一章只做工具和测试，不做命令。

## 背景

- `drugox module resource add order order_item` 要把模块样板 `product` 渲染成 `order_item` 的代码，放进已有的模块 `order`。同一个包里已经有 `order` 的 `record`、`HTTP`、`NewRepo` 等名字，新资源的同名声明要改成带资源名的（`orderItemRecord`、`OrderItemHTTP`、`NewOrderItemRepo`）；`parseID` 这类工具目标模块已经有时，新文件里的那份要删掉。改名和删除都只对渲染好的样板做，不碰用户的代码。
- `gomerge.go` 已有的东西先读一遍：`goFile`（`parseGoFile` 解析，带 `fset`、`ast`、`src`）、`declNames`（方法写成 `<类型>.<方法>`）、`findDecl`、`declStart`、`imports`、`usedImports`、`goEditor`。`parseGoFile` 用了 `parser.SkipObjectResolution`；这一章需要区分包级名字和局部变量，可以在改名时另外解析一遍，不要改 `parseGoFile` 的行为（`module_consumer.go` 在用）。
- 样板里会遇到的容易改错的写法（都在 `templates/module/internal/module/product/`）：
  - `entry/cmd.go` 里要改的包级函数叫 `Command`，同一个文件里到处是 `*cobra.Command`、`cmd.AddCommand`：选择器 `x.Name` 的 `Name` 不能改。
  - `entry/http.go` 里要改的类型叫 `HTTP`，注释里有“HTTP 接口”“HTTP 状态码”这样的普通词。
  - `data/product.go` 里要改 `record`、`find`，有方法接收者 `func (rec record) toBiz()`、`func (record) TableName()`，有 `&record{}`、`[]record`。
  - `entry`、`service`、`data` 的文件引用 `biz.ErrNotFound`、`biz.StatusActive`，测试引用 `biztest.NewRepo`、`biztest.Repo`：别的包里的名字改了，这里的引用要跟着改。

## 步骤

- [x] 1.1 读 `gomerge.go`、`gomerge_test.go`，以及上面列的四个样板文件。
- [x] 1.2 在 `gomerge.go` 加改名。建议的形状（可以调整，但第 4 章按这个用）：

  ```go
  // identRenames 是对一个文件做的改名。
  type identRenames struct {
      own      map[string]string            // 本包的包级名字 → 新名字
      imported map[string]map[string]string // 导入路径 → 那个包的导出名字 → 新名字
      prose    []string                     // own 里可以在注释正文里整词替换的名字
  }

  // rename 返回按 r 改名之后的源码，已经 gofmt。
  func (f *goFile) rename(r identRenames) ([]byte, error)
  ```

  代码里的规则：
  - 包级声明的名字在 `own` 里的，改掉；文件里引用它的标识符一起改，包括方法的接收者类型、类型表达式、复合字面量的类型。
  - 不改：选择器 `x.Name` 里的 `Name`（字段、方法、别的包的名字）；结构体类型里的字段名；复合字面量里当字段名用的 key；方法名；被局部变量、参数遮住的同名标识符。
  - `x.Name` 的 `x` 是导入的包（按 `f.imports()` 找到路径）、路径在 `imported` 里、`Name` 在那张表里时，把 `Name` 改掉。
- [x] 1.3 注释里的规则：
  - 声明的文档注释以它的名字开头（`// HTTP 是……`）：名字改了，开头的名字跟着改。
  - `prose` 里的名字，在所有注释里整词出现时改掉（前后不是 ASCII 字母、数字、下划线，前面不是 `.`）。`prose` 由调用方给，只放不会和普通词混淆的名字（如 `httpError`、`toRecord`、`NewHTTP`），`HTTP`、`Command`、`record`、`find` 不放。
  - 注释里的 `biz.ErrNotFound` 这种“包名.名字”，按 `imported` 改（包名按文件的导入找路径）。
- [x] 1.4 加删除声明：

  ```go
  // without 返回删掉 names 里的包级声明（连同文档注释）之后的源码，因此用不到的导入一起去掉，已经 gofmt。
  func (f *goFile) without(names []string) ([]byte, error)
  ```

  - 名字的写法同 `declNames`。一个 `const (...)`、`var (...)` 块里只删其中几个名字时，只删那几行；块删空了连块一起删。
  - 导入只去掉“被删的声明用到、剩下的代码用不到”的，别的导入不动。
  - 不属于任何声明的注释（如 `service/product.go` 里 `// Input 的 json 标签名是……` 那段）留着。
- [x] 1.5 在 `gomerge_test.go` 写表格测试 `TestRenameIdents`、`TestWithoutDecls`，子测试名和断言说明用英文。至少覆盖：
  - 声明和各种引用都改了（类型、函数、变量、常量，接收者，`&T{}`、`[]T`）。
  - 选择器不改：`*cobra.Command`、`cmd.AddCommand`、`h.find`。
  - 字段名和字面量里的字段 key 不改：`type T struct{ find int }`、`T{find: 1}`。
  - 局部变量遮住时不改：`func f() { seed := 1; _ = seed }`。
  - 别的包的引用：`biz.ErrNotFound` 改，导入起了别名时也改，没在 `imported` 里的包不动。
  - 注释：文档注释开头的名字改；`prose` 里的名字在正文里改；`HTTP 接口` 这样的普通词不改；`biz.ErrNotFound` 改。
  - 结果是 gofmt 过的、能解析。
  - `without`：删函数、删类型连同它的方法要不要一起删由 `names` 决定（只删列出的）；删掉后多余的导入没了、还在用的导入留着；游离的注释留着；常量块里只删一个。
  - 再加一个拿真实样板的用例：对 `templates.Module()` 里的 `internal/module/product/entry/cmd.go` 把 `Command` 改成 `ProductCommand`，结果里 `cobra.Command` 的个数和原来一样，`func ProductCommand(` 有一个，`func Command(` 没有。读样板文件可以用 `module_new_test.go` 的 `readFS`；文件带功能标记，直接解析原文即可（标记是注释）。

## 不要做

- 不改 `parseGoFile`、`goEditor` 和 `gomerge.go` 里已有函数的签名和行为。
- 不做命令、不碰 `module_consumer.go`（第 3 章在改）、不新建 `module_resource*.go`（第 2、4 章的）。
- 不引入新的依赖（`golang.org/x/tools` 等），只用标准库的 `go/ast`、`go/parser`、`go/token`、`go/format`。

## 怎么算做完

- 第一、二条：格式和 `go vet` 通过。
- 第三条：这一章的两个测试通过。
- 第四条：包里原有的测试不受影响。
