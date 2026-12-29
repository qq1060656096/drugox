# 第 3 章 批量导入：消息队列

简体中文 | [English](03-queue.en.md)

图书馆一次要登记一批书。HTTP 接口只把每本书作为一条消息发到队列，由消费者逐条登记。这一章用profile `queue` 弄清一条消息从发送到消费、重试、进死信的全过程，再给自己的模块加上队列。

## 目标

- 知道一条消息怎么发送、怎么被消费，失败后怎么重试、进死信、重放。
- 知道为什么消费要幂等，示例是怎么做到的。
- 用 `--with-queue` 给自己的模块加上队列。

## 前提

- 第 1 章装好的 drugox。
- 不需要 Kafka：示例用数据库做队列的后端（`--queue database`），消息存在 SQLite 文件 `runtime/queue.db` 里。

## 步骤

1. 生成项目并初始化：

   ```bash
   drugox new library-queue --profile queue --mod-path example.com/library
   cd library-queue
   make init      # 执行迁移，建 topic 和消费组
   ```

   profile 缺的能力会自动补上：profile `queue` 会补上 `--queue database`。

2. 照生成项目 `README.md` 里“示例”一节的步骤跑一遍：
   - 先只运行 `make run`，不运行消费者，提交三本书，用 `queue status` 看到消息积压在队列里；
   - 再另开一个终端运行 `make consumer`，结果是同一本书的两种写法只登记了一本，无效的那本进了死信；
   - 最后用 `queue dead-letter show`、`skip`、`replay` 处理死信。

3. 读代码：发送。`internal/module/bookimport/service/book_import.go` 的 `ImportBooks` 把每本书编成一条 `mqueue.Message`，key 是规范化的 ISBN，一次同步发出去（`producer.Send`）。返回时消息已经存进队列，所以接口返回的是 `accepted`，不是登记了几本。key 相同的消息进同一个分区，按顺序处理。`bookimport` 没有自己的 `biz`，所以一批几本（1~100 本）就在 `ImportBooks` 里检查；图书本身不在这里检查，留给消费时 book 模块的 `biz`。生产者是在 `module.go` 的 `Boot` 里按名字取到的：`a.Queue.MustConnection("main").Producer("bookimport")`。

4. 读代码：消费。`module.go` 的 `Consumers` 返回 `[]app.Consumer`，把消费组 `book.importer` 交给 `entry.Consumer` 的 `BookImport` 方法。`entry/consumer.go` 把消息解码后调用 service 的 `HandleBookImport`，再按返回的错误决定怎么处理：
   - 消息解不开、图书不合法：包成 `mqueue.Permanent`，不重试，直接进死信；
   - 其他错误（比如写库失败）原样返回，按消费组配置的 `attempts`、`backoff` 原地重试，次数用完后进死信。

5. 读代码：幂等。同一条消息可能投递不止一次，比如处理完、还没提交消费位置时进程就退出了。`HandleBookImport` 把图书拼成 book 模块的 `biz.RegisterBookParams`，调用它的 `RegisterBookIfAbsent`：先校验图书，ISBN 已经登记过时什么都不做。所以重复投递、重放死信都不会重复登记，也不会改写已经登记的书。什么时候会重复、还有哪种去重的做法，见 [mqueue：重复和幂等](../../mqueue/README.md#重复和幂等)。

6. 读配置。`config/config.yaml` 的 `queue` 段，连接 `main` 下面声明了：
   - topic `book.import`（3 个分区）和死信 topic `book.importer.dlq`；
   - 生产者 `bookimport`；
   - 消费组 `book.importer`。它的 `attempts: 5`、`backoff: 1s`、`on_exhausted: dead_letter` 决定了失败时怎么处理。

7. 在本章的 `library-queue` 项目里增加订单模块。先停掉第 2 步的消费者。生成模块后，先下单并查看积压，再启动消费者，让它加载新消费组。

   ```bash
   drugox module new order --with-queue
   make init                                   # 建 orders 表、topic 和消费组
   go run ./cmd/app order create --name Desk   # 保存后发一条新建事件
   go run ./cmd/app queue status               # order.audit: LAG = 1
   make consumer                               # 另开终端运行，日志里有 msg="order created" ... id=1
   ```

   `--with-queue` 做了这几件事：
   - 在 `config/config.yaml` 的队列连接 `main` 下加上 topic `order.created`、死信 `order.audit.dlq`、生产者 `order` 和消费组 `order.audit`，原有的配置和注释不动；
   - `service/event.go`：定义事件 `OrderCreatedEvent`，记录保存之后发出去；
   - `entry/consumer.go` 和 `module.go` 的 `Consumers`：注册消费组 `order.audit`。

   回到原来的终端，再执行 `go run ./cmd/app queue status`，确认 `order.audit` 的积压降到 0。`app` 在消费入口绑定了 `mdb.Default`。如果 `service/event.go` 里的 `HandleOrderCreated` 需要写库，把收到的 `ctx` 传给用例，仓储就能调用 `mdb.Default.DB(ctx)`。

## 进一步了解

- **事件在记录保存之后才发**：发送失败时，记录已经保存了，请求却报错。客户端这时断开不影响发送，最多等 `delivery_timeout`。写库和发消息都要成功时，用第 5 章的发件箱。
- **让已有的模块处理一个 topic**。例如，先用 `drugox module new shipment` 生成发货模块，再用 `drugox module consumer add shipment --connection main --topic order.created --group shipment.create` 给模块加上处理函数、注册和配置，见 [drugox 命令行：给已有的模块加消费处理](../../cmd/drugox/README.md#给已有的模块加消费处理)。完整的例子见[从小项目到大项目：加模块和消息队列](../grow/04-queue.md)。
- **让已有的模块发消息，或者再加一种事件**：要加的东西就是上面 `--with-queue` 做的那几件，要改哪几个文件、配置里加什么，见 [drugox 命令行：给已有的模块加事件](../../cmd/drugox/README.md#给已有的模块加事件)。照着做最省事的办法，是交给 AI 编程助手，见[第 2 章：进一步了解](02-module.md#进一步了解)。
- **失败处理和死信**：`attempts`、`backoff`、`on_exhausted`，以及死信的查看、重放、跳过，见 [mqueue：失败处理](../../mqueue/README.md#失败处理)、[mqueue：死信](../../mqueue/README.md#死信)、[app：queue 命令](../../app/README.md#queue-命令)。
- **消费者是单独的进程**：`serve` 不消费消息，消费者用 `queue consumer run` 单独运行，可以和 HTTP 服务分开扩缩容。一个消费组里同时干活的进程数不超过分区数，见[部署和运维：进程](../guides/deploy.md#进程)。进程被杀掉后，它的分区要过 `session_timeout`（45 秒）才由别的进程接手，见 [mqueue：进程退出后谁接手](../../mqueue/README.md#进程退出后谁接手)。
- **换成 Kafka**：生成项目时用 `--queue kafka`，代码不用改，见 [mqueue：驱动](../../mqueue/README.md#驱动)。消费别的系统写的 topic，见[第 8 章](08-existing-kafka.md)。
- **租户随消息走**：这一章的项目不分租户。多租户的项目里（第 6 章），发消息时 ctx 里的租户 ID 写进消息的 `x-tenant-id` header，处理时再放回 ctx。

## 相关概念

- [mqueue：对象](../../mqueue/README.md#对象)：连接、生产者、消费者和消费组。
- [mqueue：配置](../../mqueue/README.md#配置)
- [架构概览：应用内核和模块](../architecture.md#应用内核和模块)：`Consumers` 什么时候调用。

上一章：[第 2 章 写自己的模块：书评](02-module.md) · 下一章：[第 4 章 借阅：事务和并发](04-transactions.md)
