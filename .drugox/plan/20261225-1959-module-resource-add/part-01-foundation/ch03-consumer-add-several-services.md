---
id: ch03
title: 模块有几个 service 时 consumer add 也能自动注册
part: 1
depends_on: []
status: done
touches:
  - cmd/drugox/internal/cli/module_consumer.go
  - cmd/drugox/internal/cli/module_consumer_test.go
verify:
  - 'test -z "$(gofmt -l cmd/drugox/internal/cli)"'
  - 'go vet ./cmd/drugox/...'
  - 'go test -count=1 -run "TestConsumerAdd" ./cmd/drugox/internal/cli/'
  - 'go test -count=1 ./cmd/drugox/internal/cli/'
---

## 目标

模块的 `Module` 函数里有几个 service 变量、其中一个是和模块同名的 service 时，`drugox module consumer add` 用它处理消息，并自动在 `module.go` 里注册消费组，不再退成“打印出来手工加”。

## 背景

- 后面要做的 `drugox module resource add order order_item` 会在模块 `order` 的 `Module` 函数里加第二个 service 变量：

  ```go
  var svc *service.OrderService
  var orderItemSvc *service.OrderItemService
  ```

- 2026-12-25 在这样的模块上试过 `drugox module consumer add order --connection main --topic a.b --group order.ab --dry-run`：代码照样生成，但输出里有

  ```
  没能在 internal/module/order/module.go 里自动注册消费组（Module has 2 service variables）；把下面的内容手工加进去应用才能启动……
  ```

  也就是加了资源之后，本来能自动做的事变成要手工做。
- 相关代码都在 `cmd/drugox/internal/cli/module_consumer.go`：
  - `readConsumerModule` 决定由哪个 service 处理消息：模块已经有 `Consumer` 时用它的；否则 `len(m.vars) == 1` 时用那个变量的类型；否则看 `service` 包里的 `XxxService` 类型，只有一个就用它，不然用和模块同名的 `<模块>Service`（没有就新建）。
  - `newConsumerRegistration` 只在 `len(m.vars) == 1` 时把样板里的 `{ return svc }` 换成变量名。
  - `consumerRegistration.add` 在 `len(r.m.vars) > 1` 时返回 `%s has %d service variables`，`== 0` 时返回 `no variable in %s holds the %s`。
- 测试在 `module_consumer_test.go`。`TestConsumerAddManualRegistration` 里 `saas` 的 `tenants`（变量 `databases *service.DatabaseService`、`register *service.RegisterService`，没有 `TenantsService`）现在断言原因是 `Module has 2 service variables`、新建 `TenantsService`。

## 步骤

- [x] 3.1 读 `readConsumerModule`、`newConsumerRegistration`、`consumerRegistration.add` 和 `TestConsumerAddManualRegistration`。
- [x] 3.2 改规则：
  - `readConsumerModule`：模块没有 `Consumer`、`Module` 函数里有几个 service 变量时，其中正好有一个的类型是 `<模块>Service`，就用它；别的情况照原来的规则。
  - `newConsumerRegistration` 和 `add`：不再看变量的总数，看类型是 `m.svcType` 的变量有几个。正好一个时用它的名字注册；没有时返回 `no variable in <函数名> holds the <类型>`；多于一个时返回说明有几个这样的变量的错误。
  - 相关的注释跟着改（中文）。
- [x] 3.3 改测试：
  - 加一个用例：空项目加数据库队列（`newProject(t, "--queue", "database")`），`moduleNew` 生成 `order`，用 `writeText` 在它的 `module.go` 里 `var svc *service.OrderService` 后面加一行 `var orderItemSvc *service.OrderItemService`（这些测试不编译项目，不用真的有这个类型），再 `consumerAdd`。断言：`module.go` 里注册的是 `func() *service.OrderService { return svc }`，输出里没有 `by hand`，`service/event.go` 里的方法挂在 `OrderService` 上。
  - `TestConsumerAddManualRegistration` 的 `tenants`：仍然是手工注册、新建 `TenantsService`，原因改成新规则给出的那句。
  - 其余用例不该变；变了先确认不是改坏了。

## 不要做

- 不改 `moduleLiteral`、`serviceVars`、`serviceType`、`appendElement` 的签名和行为：第 2 章的代码在用它们。
- 不改 `cmd/drugox/README.md`：“给已有的模块加消费处理”一节里“由哪个 service 处理”那一条由第 8 章改。
- 不改命令的参数、输出的文字和配置的处理。

## 怎么算做完

- 第一、二条：格式和 `go vet` 通过。
- 第三条：`consumer add` 的测试通过，包括新用例。
- 第四条：包里别的测试不受影响。
