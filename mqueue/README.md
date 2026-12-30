# mqueue

`mqueue` 包是概念、配置名和处理模型都和 Kafka 一致的消息队列：业务代码只写发什么、怎么处理。后端是 Kafka 或数据库，两种后端共用一套代码，换后端只改配置；没处理的消息和死信不会跟着搬过去，要先处理完，步骤见[更换队列后端](../docs/guides/deploy.md#更换队列后端)。

```go
import "github.com/qq1060656096/drugox/mqueue"
```

驱动照 `database/sql` 的方式注册：本包不导入任何驱动，由应用空导入需要的驱动包。drugox 应用（`app` 包）已经空导入了两个内置驱动：

- [`mqueue/kafka`](kafka/doc.go)：Kafka，用 franz-go 连接。
- [`mqueue/database`](database/doc.go)：消息存在 `database` 段的一个库里，支持 SQLite、MySQL、PostgreSQL、SQL Server、Oracle。

## 特点

- **和 Kafka 一致**：topic、分区、offset、消费组、`auto_offset_reset`、`session_timeout` 都是 Kafka 的概念和配置名。Kafka 连接上，消费组就是 Kafka 的消费组，用 Kafka 自带的工具看到的积压和 `queue consumer lag` 一样。
- **换后端不改代码**：重试、死信、header、租户、校验都只做一份，后端只管读写、分区和消费组，两种后端跑同一套一致性测试。
- **配置写全**：每一项都必填，没有默认值。写错、多写、少写都在启动时失败，错误一次报全，每条指出是哪一项。
- **代码只给名字**：生产者按名字取，消费者只给 `group_id` 和处理函数；订阅哪些 topic、失败了怎么办都在配置里，运维照着配置建 topic 和消费组。
- **至少一次**：一次处理一条，分区内按顺序，处理完才提交 offset。失败原地重试，次数用完后进死信或丢弃。
- **死信可查可重放**：每个消费组有专用的死信 topic 和死信消费组，`queue dead-letter` 命令查看、重新处理、跳过。

## 快速开始

配置（`config/config.yaml` 的 `queue` 段）：

```yaml
queue:
  - name: main                              # 连接名：按用途起名，代码、命令行、日志里用它
    connection:                             # 后端和它自己的参数；换后端改这一块和 producers 的参数
      driver: kafka
      bootstrap_servers: "${KAFKA_BOOTSTRAP_SERVERS}"
      client_id: shop
      security_protocol: SASL_SSL
      sasl_mechanism: SCRAM-SHA-256
      sasl_username: "${KAFKA_USERNAME}"
      sasl_password: "${KAFKA_PASSWORD}"
    topics:                                 # 这个连接上程序读写的所有 topic，死信 topic 也在这里
      - name: order.created
        partitions: 6
        retention: 168h
      - name: order.inventory.dlq
        partitions: 3
        retention: 720h
    producers:
      - name: order
        delivery_timeout: 120s
        acks: all
        enable_idempotence: true
        compression_type: zstd
    consumers:
      - group_id: order.inventory
        topics:
          - order.created
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 5
        backoff: 1s
        on_exhausted: dead_letter
        dead_letter_topic: order.inventory.dlq
        dead_letter_group_id: order.inventory.dead-letter
```

代码（模块里）：

```go
func Module() app.Module {
	return app.Module{
		Name: "order",
		Boot: func(_ context.Context, a *app.App) error {
			q := a.Queue.MustConnection("main") // 总是先取连接
			orders = q.MustProducer("order")
			return nil
		},
		Consumers: func(*app.App) []app.Consumer {
			return []app.Consumer{{Connection: "main", GroupID: "order.inventory", Handler: reserveStock}}
		},
	}
}

// 发送：同步，返回每条消息的 partition 和 offset
res, err := orders.Send(ctx, "order.created", mqueue.Message{Key: "A1001", Value: b})

// 处理：返回错误时原地重试；再试也没用的返回 Permanent
func reserveStock(ctx context.Context, m mqueue.TopicMessage) error {
	var o OrderCreated
	if err := json.Unmarshal(m.Value, &o); err != nil {
		return mqueue.Permanent(err)
	}
	return stock.Reserve(ctx, o.OrderID) // 必须能重复执行
}
```

部署：

```bash
app migrate up                  # 数据库连接要先建表
app queue topic create --all    # 建出还不存在的 topic，已有的不动
app queue consumer create --all # 给消费组定下起始位置，已有的不动
app serve                       # HTTP 服务，只发送
app queue consumer run --all    # 独立的进程运行消费者
```

不用 `app` 时，自己解码配置后调用 `mqueue.New(cfg, env)`，注册完消费者调用 `CheckConsumers`，再用 `Run` 运行。[database/example_test.go](database/example_test.go) 是一个完整的程序，只用公开的 API：用 `mconfig` 读配置、`mdb` 打开 SQLite 文件库，把 `mdb.Manager.Conn` 作为 `Env.DB` 交给 mqueue，用 `database.Schema` 建队列的表，再建 topic、消费组，发一条消息、处理它。

## 对象

对象只有三个，消息有两种：

| 对象 | 怎么得到 | 说明 |
| --- | --- | --- |
| `Connection` | `Manager.MustConnection(name)` | `queue` 段的一项，对应一个后端。它是入口，代码里总是先取连接 |
| `Producer` | `Connection.MustProducer(name)` | 配置里的一组发送参数，不绑定 topic，发送 `Message` |
| `Consumer` | `Connection.MustConsumer(groupID, handler)` | 给配置里的一个消费组注册处理函数，收到 `TopicMessage` |

- `Message` 是 `Key`、`Value`、`Headers`。
- `TopicMessage` 是 `Message` 加上 `Topic`、`Partition`、`Offset`、`Time`、`Attempt`（第几次处理，从 1 起）。

topic 不是对象，只是连接的配置里的一个名字和对它的要求。`MustX` 出错时 panic，只在启动装配时用；`X` 返回错误。

## 配置

`queue` 段是连接的列表。每一项都必填，没有默认值；用不到的 `topics`、`producers`、`consumers` 可以整块不写。名字（`name`、`group_id`）就是后端里的真实名字。名字不可以有空白和控制字符，其余限制由后端决定。

### 连接

| 配置项 | 说明 |
| --- | --- |
| `name` | 连接名，在 `queue` 段里唯一。按用途起名（`main`、`events`），换后端时不改 |
| `connection.driver` | `kafka` 或 `database` |
| `connection` 的其他项 | 后端自己的参数，见 [Kafka](kafka/doc.go)、[数据库](database/doc.go) |

Kafka：`bootstrap_servers`、`client_id`、`security_protocol`；`SASL_` 开头的协议另填 `sasl_mechanism`、`sasl_username`、`sasl_password`；可选 `ssl_ca_location`。

数据库：`database_group`、`database_connection` 引用 `database` 段里的一个库，`poll_interval` 是多久看一次有没有新消息。

### topics

| 配置项 | 说明 |
| --- | --- |
| `name` | topic 名，在连接里唯一 |
| `partitions` | 分区数，至少为 1 |
| `retention` | 保留时间，不可以为负，`0` 表示永久保留 |

`partitions`、`retention` 是应用对这个 topic 的要求：`queue topic create` 照它建，`queue topic list` 拿它和后端里的实际值对照。实际值不一样不影响启动和收发，只有 topic 不存在才算错。

### producers

| 配置项 | 说明 |
| --- | --- |
| `name` | 生产者名，在连接里唯一 |
| `delivery_timeout` | 一次发送最多等多久，大于 0 |
| `acks`、`enable_idempotence`、`compression_type` | 只有 Kafka 连接有，必填；数据库连接上不可以写 |

### consumers

| 配置项 | 说明 |
| --- | --- |
| `group_id` | 消费组 ID，在连接里唯一。代码里注册消费者、命令行里都用它 |
| `topics` | 订阅的 topic，至少一个，不重复，都在这个连接上声明过，不可以是死信 topic |
| `auto_offset_reset` | 还没有位置的分区从哪里开始读：`earliest` 或 `latest` |
| `session_timeout` | 进程挂掉多久后它的分区交给别的进程，大于 0，见[进程退出后谁接手](#进程退出后谁接手) |
| `auto_commit_interval` | 多久提交一次处理到的位置，`0` 表示每条处理完立即提交 |
| `handle_timeout` | 处理一条消息的超时，大于 0 |
| `attempts` | 一条消息一共处理几次，至少为 1 |
| `backoff` | 两次处理之间等多久，每次翻倍，最长 1 小时 |
| `on_exhausted` | 次数用完后怎么办：`dead_letter` 进死信，`drop` 丢弃 |
| `dead_letter_topic` | 死信 topic，`dead_letter` 时必填，`drop` 时不可以写。只属于这个消费组 |
| `dead_letter_group_id` | 死信消费组，填写条件同上。只属于这个消费组，不可以是别的 `group_id` |

配置里的消费组要和代码里注册的一一对应：配置里没有的 `group_id` 在注册的那一句（`Connection.Consumer`）失败，配置里有而没有注册的由 `CheckConsumers` 报出。用 `app` 时由它注册模块返回的消费者、调用 `CheckConsumers`，错误在 `New` 里一次报全。

### 校验

`Config.Validate`（`app` 加载配置时调用）检查配置本身，不连后端。所有错误一次报出，每条带配置路径，有名字的用名字，没有名字的用下标：

```text
queue[main].consumers[order.inventory].backoff: required
queue[main].producers[order].acks: not supported by driver database
queue[main].topics[2].name: required
queue[main].consumers[order.inventory].topics[0]: topic "order.paid" is not declared in queue[main].topics
```

启动时不连后端；数据库连接引用的库不存在时在 `New` 里报错。

## 发送

```go
res, err := q.MustProducer("order").Send(ctx, "order.created", msgs...)
```

- 同步发送，返回 `nil` 时消息都已经按生产者的参数写入。一次可以发多条，都发往同一个 topic，返回每条的 `Partition` 和 `Offset`（`int64`）。
- 同一个 key 进同一个分区（Kafka 默认的 murmur2，见 `KeyPartition`），分区内按发送的顺序处理；没有 key 的由后端分散。
- 发送前先检查，有一项不过就一条都不发：topic 没有在这个连接上声明或者是死信 topic（`ErrTopicNotAllowed`）、用了 mqueue 自己的 header（`ErrReservedHeader`）、单条超过 1000 KiB（`ErrMessageTooLarge`，key、内容和 header 合计）。
- topic 在后端里不存在时返回 `ErrTopicNotFound`，不会把它建出来。
- 最多等 `delivery_timeout`，ctx 更早结束（如客户端断开）时马上返回错误。超时或出错时不知道写没写进去，mqueue 不自动重发：写库和发送之间不丢由业务的本地消息表兜底，重复由处理函数去重。
- Kafka 连接上，返回错误的消息可能过一会儿才写进去：Kafka 变慢或短暂断开时，消息还在客户端的缓冲里，ctx 结束只让 `Send` 返回，不撤回它们，否则同一个分区里别的请求的消息也会跟着失败。它们在后台接着发，从发送算起满 `delivery_timeout` 才放弃，细节见 [kafka](kafka/doc.go)。

## 消费

```go
q.MustConsumer("order.inventory", reserveStock)
```

- 消费者由 `Manager.Run` 运行（`queue consumer run`），在独立的进程里，不在 `serve` 里。每运行一个进程，消费组里多一个成员，分区在成员之间分摊。
- 开始前检查订阅的 topic 和死信 topic 都存在，缺一个就一个消费者都不运行。
- 一次处理一条，分区内按顺序，不同的分区同时处理。处理完的位置按 `auto_commit_interval` 提交，停止时再提交一次。投递是至少一次，处理函数必须能重复执行，见[重复和幂等](#重复和幂等)。
- 处理函数的 ctx 带 `handle_timeout` 的截止时间、发送时的租户 ID 和日志字段，停止消费时不被取消。mqueue 一直等处理函数返回，不强行中断，处理函数必须守截止时间。
- 停止时（ctx 结束）不再取新消息，正在处理的那条等处理函数返回：成功的提交，失败的不重试、不进死信、不提交，下次从头处理。

### 进程退出后谁接手

一个分区同一时间只归消费组里的一个进程。进程不干了，它的分区多久交给别的进程，看它是怎么退出的：

| 怎么退出 | 多久被接手 | 为什么 |
| --- | --- | --- |
| 正常停止：收到 SIGINT、SIGTERM（Ctrl-C、`docker stop`、K8s 滚动发布） | 马上，数据库连接最多晚一秒 | 进程处理完手上那条、提交位置后自己退出消费组 |
| 异常退出：被 `kill -9`、内存不够被杀、机器断电或断网 | 过 `session_timeout`，生成的配置是 45 秒 | 进程来不及说一声。它每隔 `session_timeout` 的三分之一报一次“还在”（Kafka 上最多 3 秒），别的进程等满 `session_timeout` 没收到，才认定它挂了 |

等待的这段时间里，这些分区上的消息没人处理，`queue status` 的 `LAG` 不降，过了时间自己恢复，消息不会丢：接手的进程从提交过的位置接着处理，被杀掉时正处理到一半的那条会再处理一遍。马上把进程重新启动也要等这么久：新启动的进程是消费组的新成员，挂掉的那个成员占着的分区要等它过期才分得出来。

要接手得快些，把消费组的 `session_timeout` 调小，如 `15s`：

- 太小会误判：进程只是卡了一下（长时间的垃圾回收、网络抖动、数据库连接上续期失败），超过这个时间就被当成挂了，分区交给别人，它手上那条会被两个进程各处理一遍。
- 处理函数运行多久不影响它：处理消息时照样报“还在”，不用为了慢的处理函数把它调大，那是 `handle_timeout` 的事。
- Kafka 上要在 broker 的 `group.min.session.timeout.ms` 和 `group.max.session.timeout.ms` 之间（默认 6 秒到 30 分钟）。

### 重复和幂等

投递是至少一次：一条消息保证被处理，但可能处理不止一次。会重复的情况：

- 处理完、还没提交位置时进程退出或分区被别的进程接手，接手的进程从上次提交的位置再处理一遍。`auto_commit_interval` 越大，重复的越多。
- 处理函数做了一半返回错误，重试时前一半又做一遍。
- 发送超时：发送方不知道写没写进去，业务再发一次，队列里就有两条内容一样的消息。
- 重放死信，以及同一条消息在死信里出现两次。

所以处理函数要幂等：同一条消息处理几次，结果和处理一次一样。mqueue 不替业务去重，它不知道哪两条消息算“同一件事”。常用的两种做法，都靠数据库的唯一索引，不靠“先查有没有、再写”（两个进程同时查都查不到）：

| 做法 | 什么时候用 | 示例 |
| --- | --- | --- |
| 按业务键：消息要建的东西本身有唯一的键，已经有了就什么都不做 | 处理的结果就是一条记录 | profile `queue` 的批量导入：`bookimport` 收到一本书，按 ISBN 登记，已经登记过的不再登记、也不改写（`RegisterBookIfAbsent`），[教程第 3 章](../docs/tutorial/03-queue.md)讲了这段代码 |
| 记下处理过的事件：消息带一个事件 ID，处理的结果和“这个事件处理过了”在同一个事务里写库，事件 ID 上有唯一索引 | 结果不是一条有天然键的记录，如发通知、加减数量 | profile `standard-queue` 的通知：`notifications` 表在 `(event_id, reader_id)` 上有唯一索引，一个还书事件给一位读者只记一条通知，重复投递、重放时跳过已经通知的读者，见[教程第 5 章](../docs/tutorial/05-outbox.md) |

- 事件 ID 由发送方定，同一件事每次发出来都一样（示例是 `return:<借阅记录 ID>`），不要用发送时现生成的随机数。消息里没有能用的 ID 时用 `Topic`、`Partition`、`Offset`：同一条消息重试、重放死信时它们都不变，但发送方重发的那条是另一个 offset。
- 处理函数里调外部接口时，把事件 ID 作为接口的幂等键传过去，或者先确认接口重复调用没有影响。
- 顺序：同一个 key 的消息在同一个分区里按顺序处理，重复的那条可能晚到，处理时不要用旧消息的内容覆盖新的状态。

## 失败处理

| 处理函数 | 结果 |
| --- | --- |
| 返回 `nil` | 成功 |
| 返回错误、panic | 原地重试，一共处理 `attempts` 次，间隔从 `backoff` 起每次翻倍，最长 1 小时 |
| 返回 `mqueue.Permanent(err)` | 不再重试 |

次数用完（或 `Permanent`）后按 `on_exhausted`：

- `dead_letter`：写进死信 topic，固定等所有副本确认。写不进就一直重试，写进去之前原消息不提交，分区停在这条上。
- `drop`：记一条 error 日志（`message dropped`）后丢掉。

mqueue 没有重试 topic，也没有延迟消息。要“过一阵再试”时把 `attempts`、`backoff` 调大，或者进死信后人工 `replay`。

## 死信

每个 `dead_letter` 的消费组有专用的死信 topic 和死信消费组。死信消费组在死信 topic 上提交的 offset 是游标：之前的处理过，之后的待处理。死信带着这些 header：

| header | 内容 |
| --- | --- |
| `mqueue.topic` | 最初发送到的 topic |
| `mqueue.partition` | 最初所在的分区 |
| `mqueue.offset` | 最初在分区里的位置 |
| `mqueue.time` | 最初写入的时间 |
| `mqueue.group_id` | 哪个消费组处理失败 |
| `mqueue.attempts` | 进死信之前一共处理了几次 |
| `mqueue.error` | 最后一次的错误信息，最多 1024 字节 |
| `x-tenant-id` | 发送时的租户，有才带 |

| 命令 | 方法 | 做什么 |
| --- | --- | --- |
| `queue dead-letter list` | `DeadLetterPending` | 每个分区待处理的条数和最早一条的时间 |
| `queue dead-letter show` | `DeadLetters`、`DeadLetter` | 查看待处理的死信，或按分区、位置看某一条（处理过的也能看） |
| `queue dead-letter replay` | `ReplayDeadLetters` | 按顺序把死信交给消费组的处理函数，成功一条游标移过一条；遇到失败就停 |
| `queue dead-letter skip` | `SkipDeadLetters` | 只把游标移过去，不处理 |

`replay` 在命令自己的进程里直接调用处理函数，不往任何 topic 写：订阅同一个 topic 的别的消费组不会再收到。处理函数看到的 `Topic`、`Partition`、`Offset`、`Time` 是原消息的，`Attempt` 是死信上的处理次数加 1。`replay` 和 `skip` 必须给 `--all` 或 `--limit n`，可以用 `--partition` 只处理某些分区。

同一条消息可能在死信里出现两次（写进死信之后、提交之前进程退出）：`mqueue.topic`、`mqueue.partition`、`mqueue.offset` 相同的是同一条。

Kafka 只把没有成员的消费组的位置保留 `offsets.retention.minutes`（默认 7 天）。要把它设得不短于死信 topic 的保留时间，否则游标被清掉，处理过的死信重新显示成待处理。

## 消费已有的 Kafka

topic 是别的系统建的、消息是别的系统写的，也照常消费：mqueue 不要求消息带自己的 header，`Key`、`Value`、`Headers` 原样交给处理函数。`drugox module new <名字> --consume <topic>` 生成一个只消费它的模块，`drugox module consumer add <模块> --connection <连接> --topic <topic> --group <消费组>` 把消费处理加到已有的模块里，从头做一遍见[教程第 8 章](../docs/tutorial/08-existing-kafka.md)。

配置：

- **topic**：把已有的 topic 写进 `topics`，`partitions`、`retention` 照实际值填，用 `queue topic list` 对照。写得不一样不影响消费。
- **消费组**：想自己收一份，用一个新的 `group_id`，不影响原来的消费者；想接替原来的消费者，用它的 `group_id`，从它提交过的位置接着处理。接替时先停掉原来的消费者：drugox 的分配策略是 `cooperative-sticky`，原来的消费者只支持别的策略（如 3.0 之前的 Java 客户端默认的 `range`）时，Kafka 不让它们待在一个消费组里。
- **从哪里开始**：新的消费组用 `auto_offset_reset: latest` 时只处理以后的消息，`earliest` 时把还保留着的历史消息都处理一遍。
- **死信 topic**：建在同一个 Kafka 集群上，只有自己用。不能在上面建 topic、写消息时用 `on_exhausted: drop`。

部署：

- 用 `queue topic create <死信 topic>` 只建死信 topic。`--all` 会把声明了却不存在的 topic 都建出来，写错的名字也会变成一个空的 topic。
- `queue consumer create --all` 定下起始位置，之后写进来的消息都不会漏。
- 账号的权限见 [kafka 包的文档](kafka/doc.go)的“权限”一节。只给已有的 topic Read，写错配置也不会往里写。

处理函数要多考虑的：

- **内容不归自己管**：解码失败、缺字段时返回 `mqueue.Permanent`，进死信，不挡住后面的消息。空消息（compact 的 topic 里表示删除，`Value` 是 nil）也会收到，用 `len(msg.Value) == 0` 判断。
- **重复**：至少一次的投递会重复，按消息里的业务 ID 去重；消息里没有时用 `Topic`、`Partition`、`Offset`，重放死信时它们也不变。做法见[重复和幂等](#重复和幂等)。
- **事务消息**：生产者用 Kafka 事务时，回滚了的消息也会收到。
- **header**：同名的 header 只留最后一个。租户只从 `x-tenant-id` 取，别的系统用别的名字时，在处理函数里取出来，用 `mtenant.WithID` 放进 ctx。
- **大消息**：发送的 1000 KiB 上限不管消费。超过 1 MiB 的消息要进死信时，把死信 topic 的 `max.message.bytes` 调得比原 topic 的稍大（死信多几个 header），否则写不进去，分区会停在这条上，调大后自动接着处理。

## 多个应用共用一个后端

几个应用，或者一个应用的几个环境（如测试和预发），连同一个 Kafka 或队列库时，**topic 和消费组的名字不能相同**。后端里只有名字，不知道是哪个应用的：两个项目都用 `drugox module new order --with-queue` 时，topic 都叫 `order.created`、消费组都叫 `order.audit`，两边的消费者成了同一个消费组的成员，一个应用发的消息会被另一个应用处理掉，不报错。唯一的线索是第二个应用执行 `queue topic create` 时说 topic 已经有了。

- 名字前面加上应用名，环境也共用时再加环境名，如 `shop.order.created`、`shop.order.audit`、`shop.staging.order.created`；死信 topic 和死信消费组也一样，生产者的名字只在应用里用，不用改。
- `config/config.yaml` 和代码里的名字（生成的模块在 `module.go` 的常量）两处一起改，只改一处时启动或发送报错。上线后再改，等于换了新的 topic 和消费组，积压在旧 topic 里的消息要先处理完。
- 有意让一个应用收另一个应用的消息时，两边声明同一个 topic，`partitions`、`retention` 写一样，消费组各用各的。

共用一个队列库时，`database` 段 `queue` 分组的 DSN 填同一个库，业务库照旧各用各的，每个项目都执行 `migrate up`。建表的迁移各项目文件名和内容都一样，第一个执行的建表，后面的显示 `up to date`。不往 `migrations/queue/` 里加自己的迁移：执行记录也是共用的，序号相同、文件名或内容不同时 `migrate up` 报 `applied migration does not match its file`；drugox 升级要改队列的表时，各项目加同一个文件。

## 命令行

命令在 `app` 里，用了 mqueue 的应用都自带：

| 命令 | 做什么 |
| --- | --- |
| `queue status` | 一个消费组一行：各分区加在一起的积压、待处理的死信条数、最早一条待处理的死信的时间。先看它，再用 `consumer lag`、`dead-letter list` 看各分区 |
| `queue topic list` | 列出声明的 topic：配置的分区数、保留时间，后端里的实际值，状态 `ok`、`missing`、`partitions_mismatch`、`retention_mismatch`。只有 `missing` 时非零退出 |
| `queue topic create` | 建出还不存在的 topic，已有的不动；没声明的按 `--partitions`、`--retention` 建，`--save-config` 再加进配置文件 |
| `queue consumer list` | 列出消费组、订阅的 topic、`on_exhausted`、死信 topic、死信消费组。和 `topic list` 一起是运维要建的全部东西 |
| `queue consumer create` | 给消费组和死信消费组定下起始位置，已有的不动；配置里没有的按 `--topic`、`--auto-offset-reset` 建，`--save-config` 再加进配置文件 |
| `queue consumer lag` | 各分区已提交的位置和积压 |
| `queue consumer run` | 运行消费者 |
| `queue dead-letter list/show/replay/skip` | 见[死信](#死信) |

- 会改动东西或运行消费者的命令（`topic create`、`consumer create`、`consumer run`）必须给名字或 `--all`；只读的命令不给名字时列出全部。
- 名字在几个连接上都有时用 `--connection` 指明。
- `topic create`、`consumer create` 加 `--dry-run` 时什么都不改，只打印数据库连接上要执行的 SQL，交给 DBA 执行；Kafka 连接跳过。
- 表格的表头和内容、`dead-letter show` 的各项不翻译，空格子写 `-`，脚本可以按空白分列。

## 租户和日志

发送时 ctx 里的租户 ID（`mtenant.WithID`）随消息写进 `x-tenant-id` header，处理时放回处理函数的 ctx。处理函数的 ctx 里带日志字段 `group_id`、`topic`、`partition`、`offset`、`attempt`，有租户时还有 `x-tenant-id`，用这个 ctx 记的日志都带着它们。

mqueue 不在日志里写消息的 key、内容和 header。用数据库做后端时，写入消息的那条 INSERT 带着它们，所以不进 SQL 日志，慢或失败时也不记，失败的原因看 `Publish` 返回的错误；队列的其他 SQL 照常记。

mqueue 记的日志文字固定，可以用来配告警（`app` 里写进 `queue` 通道）：

| 文字 | 级别 | 什么时候 |
| --- | --- | --- |
| `consumer started`、`consumer stopped` | info | 一个消费组的成员开始、停止 |
| `consumer failed` | error | 后端拒绝（如没有权限），所有消费者停止 |
| `message handling failed` | warn | 处理函数失败一次，带 `attempt` 和 `error` |
| `handler panicked` | error | 处理函数 panic，带调用栈 |
| `handler still running after handle_timeout` | error | 过了 `handle_timeout` 处理函数还没返回 |
| `message moved to dead letter topic` | error | 进了死信，带死信的 `dead_letter_topic`、`dead_letter_partition`、`dead_letter_offset` |
| `message dropped` | error | `drop` 丢掉了一条消息 |
| `write dead letter failed, retrying` | error | 写死信失败，接着重试 |
| `commit failed` | warn | 提交位置失败，接着重试 |
| `dead letters replayed`、`dead letters skipped` | info | `replay`、`skip` 处理了多少条 |
| `dead letter replay stopped` | error | `replay` 停在一条失败的死信上 |

## 驱动

一种后端实现 `Driver`、`Conn`、`Claim`（用 SQL 的后端再实现 `SQLPrinter`），在 `init()` 里用 `Register` 注册。驱动只管读写、分区和消费组；后端自己的参数经 `DecodeOptions` 解码，不认识的项报 `not supported by driver <名字>`。新驱动用 `internal/mqueuetest` 的一致性测试（`mqueuetest.Run`）验证。

| | Kafka | 数据库 |
| --- | --- | --- |
| 消费组 | Kafka 的消费组 | 成员记在表里，规则同 Kafka：粘性分配，成员变化最多一秒后重新分配，交出分区超时后放掉 |
| 读到新消息 | 立即 | 本进程发的立即，别的进程发的最多晚 `poll_interval` |
| 保留时间 | Kafka 按 `retention.ms` 删 | 运行着的消费者每分钟按配置删一次，没有消费者运行时不删 |
| `--dry-run` | 跳过 | 打印建 topic、定起始位置的 SQL |
| 建表 | 不需要 | 迁移，见 [database](database/doc.go) |

## 不做的事

异步发送、事务和恰好一次、重试 topic、延迟消息、批量处理、指标、客户端证书都不做。

## 错误处理

| 错误 | 什么时候 |
| --- | --- |
| `ErrUnknownDriver` | 配置里的 `driver` 没有注册 |
| `ErrConnectionNotFound`、`ErrProducerNotFound`、`ErrGroupNotFound` | 按名字取的连接、生产者、消费组配置里没有 |
| `ErrInvalidConsumer` | 处理函数为 nil、同一个消费组注册两次、配置里的消费组没有注册 |
| `ErrTopicNotAllowed` | 发往没声明的 topic 或死信 topic |
| `ErrTopicNotFound` | topic 在后端里不存在 |
| `ErrMessageTooLarge`、`ErrReservedHeader` | 消息超过 1000 KiB、用了 mqueue 自己的 header |
| `ErrNoDeadLetter` | 对 `drop` 的消费组查看、处理死信 |
| `ErrDeadLetterNotFound` | 死信 topic 上没有这个位置的死信 |
| `*DeadLetterError` | `ReplayDeadLetters` 停在一条失败的死信上，带分区、位置和处理函数的错误 |
| `*database.MissingTablesError` | 数据库后端：连接用的库里还没有队列的表，要先执行迁移 |
| `ErrUnsupported` | 后端不支持这个操作，如 Kafka 连接上打印 SQL |

## API 一览

| 名字 | 说明 |
| --- | --- |
| `New(cfg, env, opts...)` | 校验配置、创建连接，不连后端 |
| `Manager.Connection`、`MustConnection`、`Connections` | 取连接 |
| `Manager.CheckConsumers` | 对照配置里的消费组和注册的消费者 |
| `Manager.Run(ctx, consumers...)` | 运行消费者，不给时运行全部 |
| `Manager.Close` | 关闭所有连接 |
| `Connection.Producer`、`MustProducer` | 取生产者 |
| `Connection.Consumer`、`MustConsumer` | 注册消费者 |
| `Connection.Topics`、`CreateTopic`、`CreateTopicSQL` | 查看、建声明的 topic |
| `Connection.CheckTopicSpec`、`CreateTopicSpec`、`CreateTopicSpecSQL` | 校验、建还没有声明的 topic |
| `Connection.Groups`、`CreateGroup`、`CreateGroupSQL`、`Lag` | 查看消费组、定起始位置、查看积压 |
| `Connection.CheckGroupSpec`、`CreateGroupSpec`、`CreateGroupSpecSQL` | 校验、建配置里没有的消费组（`GroupSpec`） |
| `Connection.DeadLetterPending`、`DeadLetters`、`DeadLetter`、`ReplayDeadLetters`、`SkipDeadLetters` | 死信 |
| `Producer.Send(ctx, topic, msgs...)` | 同步发送 |
| `Permanent(err)`、`IsPermanent(err)` | 不再重试的错误 |
| `KeyPartition(key, n)` | key 的分区，给驱动用 |
| `Register`、`Drivers`、`DecodeOptions` | 驱动 |

## 测试

```bash
go test ./mqueue/... ./internal/mqueuetest/...
```

核心的测试用 `internal/mqueuetest` 里只给测试用的进程内驱动 `memory`。Kafka 驱动默认在 franz-go 的 kfake 上跑一致性测试；数据库驱动默认在 SQLite 上跑。连真实的 Kafka 和其他数据库的集成测试见 `internal/testutil` 的环境变量：

```bash
DRUGOX_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test -tags integration ./mqueue/kafka/...
```
