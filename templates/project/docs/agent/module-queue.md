# 给已有模块加消息

适用于：模块要在某件事发生后发一条消息（事件），由本模块或别的模块异步处理，如新建订单后发通知、同步到别的系统。先读 [module-reference.md](module-reference.md) 的公共步骤，下面只写这项功能特有的部分。

项目要有队列：`.drugox.yaml` 的 `queue` 是 `database` 或 `kafka`。是 `none` 时停下来告诉用户，项目生成时没有选队列，不能用这种方式加。

## 生成参照

```bash
go tool drugox module new order_ref --no-register --with-queue [租户参数]
```

参照演示的是：新建记录后把新建事件发到 topic `order_ref.created`，本模块的消费组 `order_ref.audit` 处理它，失败时重试，次数用完进死信。

## 移过来的部分

| 参照里 | 放到目标模块 |
| --- | --- |
| `config/config.yaml` 队列连接 `main` 下新加的 topic、生产者、消费组 | 不删，就地改名：`order_ref.created` → `order.created`，生产者 `order_ref` → `order`，消费组 `order_ref.audit` → `order.audit`，死信 topic `order_ref.audit.dlq` → `order.audit.dlq`，`dead_letter_group_id` 的 `order_ref.audit.dead-letter` → `order.audit.dead-letter` |
| `module.go` 的常量 `connection`、`producer`、`topicCreated`、`groupAudit` | `module.go`，值和配置里改好的名字一致 |
| `module.go` 的 `Boot`：检查 `a.Queue`、取生产者 `a.Queue.MustConnection(connection).Producer(producer)`、`service.WithEvents(p, topicCreated)` | 目标的 `Boot` 里对应的位置 |
| `module.go` 的 `Consumers`：`entry.NewConsumer`，返回的 `app.Consumer` 列表把消费组交给方法 | `module.go` 的 `app.Module`；目标已有 `Consumers` 时往列表里加一项 |
| `service/event.go`：`Option`、`WithEvents`、`Producer`、事件 `OrderRefCreatedEvent`、`publishCreated`、`HandleOrderRefCreated` | `service/event.go` |
| `service/order_ref.go`：`OrderRefService` 的字段 `producer`、`topic`，`NewOrderRefService` 的 `opts ...Option` 参数和应用选项的循环 | 目标的 `OrderService` 和 `NewOrderService`；目标已有选项时合并 |
| `service` 里 `CreateOrderRef` 保存后调用 `publishCreated` 的那几行 | 在用户要发事件的那个 service 方法里调用 |
| `entry/consumer.go`：`Consumer`、`NewConsumer`、方法 `OrderRefCreated`、`consumeError` | `entry/consumer.go`；目标已有 `Consumer` 时只加方法 |
| `service/event_test.go`、`entry/consumer_test.go` | 对应的测试文件 |

- 名字的规则：topic 是 `<模块>.<事件>`（过去式，如 `order.created`、`order.paid`），生产者是模块名，消费组是 `<模块>.<用途>`，死信 topic 是 `<消费组>.dlq`，读死信的消费组是 `<消费组>.dead-letter`。消费组上线后不要改名，改名相当于换一个新的消费组。
- 消息的 key 用记录 ID：同一条记录的消息在同一个分区里按顺序处理。value 用 JSON。
- 消息自动带上发送时 ctx 里的租户 ID（header `x-tenant-id`），消费者处理时 ctx 里是同一个租户，分租户的模块不用自己传。
- 分层：消息的格式是 service 里的事件类型（如 `OrderCreatedEvent`），和接口返回的类型分开；entry 的方法解码消息、调用 service 的 `Handle<事件>`，再用 `consumeError` 把再试也不会成功的错误（校验失败、记录不存在、租户不存在）包成 `mqueue.Permanent`，直接进死信；无法解码的消息也直接进死信。service 不引用 `mqueue.TopicMessage`。
- 处理函数要能重复执行：同一条消息可能处理不止一次。
- 一个模块有几个消费组时，`Consumer` 上每个消费组一个方法，`Consumers` 的列表里每个消费组一项。要给某个消费者加限流、去重等，用 `func(mqueue.Handler) mqueue.Handler` 形式的函数包一层再交给 `Handler`。
- 服务（`make run`）只发送；消费者另开进程运行（`make consumer`）。

## 按业务写的部分

- 哪件事发事件（新建、修改、状态变化……），在哪个 service 方法里发，消息里放哪些字段：问清楚用户。
- 谁处理：处理逻辑属于别的模块时，消费组、`Consumers`、`entry/consumer.go` 和处理方法放在那个模块里，发送的模块只放生产者和 topic。
- 不能丢消息时：参照是保存之后再发，发送失败时记录已经保存了。要保证写库和发消息都不丢，用发件箱：在同一个事务里把消息写进本地的发件箱表，再由后台任务转发到队列；做法见图书示例的 notice 模块（`drugox new --example plus` 生成的项目里），先和用户确认要不要做。

## 检查

`make check`；`make init` 建出 topic 和消费组；`make run` 和 `make consumer` 各开一个终端，触发一次发事件的操作，看消费者的日志。
