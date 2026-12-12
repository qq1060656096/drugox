# mqueue

简体中文 | [English](README.en.md)

`mqueue` 包是按 Kafka 语义设计的消息队列，对应 Drupal 的 Queue API：业务代码往 topic 发送消息，消费者在后台一条条处理。同一套代码可以跑在不同的后端上，后端由驱动实现，每个后端只用它自己的原生机制，能力以 Kafka 为上限。

```go
import "github.com/qq1060656096/drugox/mqueue"
```

| 名称 | 用途 | Drupal |
| --- | --- | --- |
| `Manager` | 按配置创建连接，取 topic，运行消费者 | `QueueFactory` |
| `Topic` | 发送消息 | `QueueInterface::createItem()` |
| `Consumer` | 一个消费者：名字、订阅的 topic、处理函数 | `@QueueWorker` 插件 |
| `Handler` | 处理一条消息 | `QueueWorkerInterface::processItem()` |
| `Permanent(err)` | 标记重试也不会成功的错误，直接进死信 | 无 |

## 进度

| 部分 | 状态 |
| --- | --- |
| 公共层：配置、分区、发送、消费循环、提交、重试、死信 | 已完成 |
| 一致性测试 `internal/mqueuetest` 和测试用的 `memory` 驱动 | 已完成 |
| `database` 驱动：SQLite、MySQL、PostgreSQL、SQL Server、Oracle | 已完成 |
| `kafka` 驱动（Kafka 3.x 及以上） | 已完成 |
| 接入 `app`：`App.Queue`、`Module.Consumers`、`queue topic list`、`queue topic create`、`queue consumer list`、`queue consumer lag`、`queue consumer run` 命令 | 已完成 |
| 项目模板 `queue`：lite 加队列，消息存在 SQLite 里，带示例消费者 `webhook_process` | 已完成 |
| 项目模板 `plus`：standard 加队列，配 Kafka 和 MySQL 两个连接，示例消费者 `webhook_process` 走 Kafka、`mail_deliver` 走 MySQL | 已完成 |
| 项目模板 `saas`：plus 加多租户，消息带着发送时的租户，消费者在这个租户的库上处理 | 已完成 |
| 死信命令：`queue dead-letter list`、`show`、`replay`、`skip` | 已完成 |

在 drugox 应用里不用自己创建 `Manager`：配了 `queue` 段时 app 创建好 `a.Queue`，模块的消费者由 `Module.Consumers` 返回，用 `queue consumer run` 命令运行，见 [app](../app/README.md#模块消费者)。下面的例子直接使用本包。

## 特点

- **Kafka 语义**：topic、分区、key、消费组、位置、至少一次投递，换后端不用改业务代码。
- **按 key 有序**：同一个 key 的消息写到同一个分区，按发送的顺序处理；分区算法和 Kafka Java 客户端一致（murmur2）。
- **多个消费者各收一份**：一个 topic 可以有多个消费者，比如下单后发邮件和做统计各处理一遍；同一个消费者跑多个实例时分摊分区。
- **配置明确**：所有 topic 都在配置里声明连接、分区数、保留时间，不自动创建；启动时检查后端里的 topic 和配置一致。
- **失败有去处**：原地重试、延迟重试、死信三级处理，每条进死信的消息都记 error 日志，死信里保留原消息的位置和错误信息。
- **平滑停止**：停止时正在处理的消息处理完、提交后才退出。

## 快速开始

配置写在 `queue` 段：

```yaml
queue:
  connections:
    default:
      driver: database
      group: queue
  topics:
    order_created:              {connection: default, partitions: 12, retention: 168h}
    order_send_email_retry_10s: {connection: default, partitions: 3, retention: 24h}
    order_send_email_dlq:       {connection: default, partitions: 3, retention: 720h}
  consumers:
    default:
      start: earliest
      session_timeout: 45s
      handle_timeout: 30s
      attempts: 3
      backoff: 1s
      commit_interval: 1s
    order_send_email:
      retry:
        - {delay: 10s, topic: order_send_email_retry_10s}
      dead_letter_topic: order_send_email_dlq
```

代码里定义消费者，发送消息，运行消费者：

```go
m, err := mqueue.New(cfg, env, []mqueue.Consumer{{
	Name:   "order_send_email",
	Topics: []string{"order_created"},
	Handler: func(ctx context.Context, msg mqueue.Message) error {
		var o Order
		if err := json.Unmarshal(msg.Value, &o); err != nil {
			return mqueue.Permanent(err) // 内容不对，重试也没用
		}
		return sendEmail(ctx, o) // 必须能重复执行
	},
}})
if err != nil {
	return err
}
defer m.Close()

// 发送：同一个订单的消息用订单号做 key，按顺序处理；返回写到的分区和位置
r, err := m.MustTopic("order_created").PublishJSON(ctx, "order:1001", order)

// 处理：一直运行到 ctx 结束
err = m.Run(ctx)
```

`example_test.go` 里有一个能直接运行的完整例子。

## 配置

### connections

| 字段 | 说明 |
| --- | --- |
| `driver` | 驱动名，必填，驱动要已注册 |
| 其他 | 驱动参数，由驱动用 `DecodeOptions` 解码，未知参数报错 |

只创建被 topic 用到的连接。

### topics

| 字段 | 说明 |
| --- | --- |
| `connection` | 所在的连接，必填 |
| `partitions` | 分区数，必填，至少 1；后端里的实际分区数必须和它一致 |
| `retention` | 保留时间，必填，`0` 表示永久保留；Kafka 不使用，由运维建 topic 时设置 |

topic 名小写字母开头，只包含小写字母、数字、下划线，最长 249 个字符，就是后端里的实际名字。消费者订阅的 topic、重试 topic、死信 topic 都要在这里声明。

topic 不自动创建：Kafka 的 topic 由运维建（测试和本地开发可以在连接上打开 `create_topics`，也用这个命令建）；数据库的 topic 用 `queue topic create` 命令建（`Manager.CreateTopics`）。

### consumers

`default` 是所有消费者的默认配置，下面 6 项都要写，不能写 `retry` 和 `dead_letter_topic`。每个消费者一段，名字和代码里的 `Consumer.Name` 一致，没写的项用默认配置：

| 字段 | 说明 |
| --- | --- |
| `start` | 新消费组从哪开始读：`earliest` 从还保留着的最早一条，`latest` 只读之后新写入的 |
| `session_timeout` | 实例多久没有心跳就把它的分区交给别的实例 |
| `handle_timeout` | 处理一条消息的超时，处理函数的 ctx 带这个截止时间 |
| `attempts` | 原地处理几次，至少 1 |
| `backoff` | 原地重试的间隔，每次翻倍，最多 1 小时；`0` 表示立即重试 |
| `commit_interval` | 多久提交一次位置，`0` 表示每条处理完立即提交 |
| `retry` | 重试 topic 列表，每档 `{delay, topic}`，只能写在消费者里 |
| `dead_letter_topic` | 死信 topic，每个消费者必须写，`""` 表示不要死信、失败的消息丢弃 |

代码里注册的消费者和配置里的消费者必须一一对应，多一个少一个都启动失败。一个消费者的所有 topic 要在同一个连接上；重试 topic、死信 topic 只属于一个消费者，业务代码不能发送到它们，其他消费者也不能订阅。

消费者名就是消费组 ID，在整个应用里唯一，不带模块名。上线后不要改名，改名相当于换成一个新的消费组，会按 `start` 重新开始读。

## 消息

| 字段 | 说明 |
| --- | --- |
| `Key` | 同一个 key 写到同一个分区；为空时轮流写到各个分区 |
| `Value` | 消息内容，编码由调用方决定，`PublishJSON` 用 JSON |
| `Headers` | 附加的 header，不能以 `mqueue.` 开头，也不能是 `x-tenant-id` |
| `Time` | 消息的时间，发送时为零值表示当前时间；Kafka 只保存到毫秒 |
| `Topic`、`Partition`、`Position` | 处理时才有：原消息的 topic、分区、位置 |
| `Attempt` | 处理时才有：累计第几次处理，从 1 开始 |

一条消息的 key、value、所有 header 加起来最多 `MaxMessageBytes`（1000KB），超过时 `Publish` 一条都不发送，返回 `ErrMessageTooLarge`。

### 发送结果

`Publish(ctx, msgs...)` 一次可以发送多条，返回 `[]PublishResult`，和 `msgs` 一一对应；`PublishJSON` 返回一个 `PublishResult`。对应 Kafka 的 `RecordMetadata`：

| 字段 | 说明 |
| --- | --- |
| `Partition` | 消息写到的分区 |
| `Position` | 消息在分区里的位置，和处理时 `Message.Position` 一样；格式由驱动决定，database 驱动和 Kafka 都是十进制数字 |
| `Time` | 消息的时间，发送时没填就是发送的时间；Kafka 只保存到毫秒 |

```go
rs, err := topic.Publish(ctx, msgs...)
if err != nil {
	return err // 没有结果；消息可能已经写入了一部分
}
for _, r := range rs {
	logger.InfoContext(ctx, "order published", slog.Int("partition", r.Partition), slog.String("position", r.Position))
}
```

返回错误时没有结果。database 驱动一次 `Publish` 是一个事务，出错时一条都没写；Kafka 可能已经写进去一部分。

## 投递保证

投递是至少一次（at-least-once），本包不去重：

- `Publish` 是同步的，返回 nil 时消息已经持久化。返回错误时消息可能已经写进去了，要不要重发由调用方决定，重发会产生重复。
- 处理成功后才提交位置。提交前进程退出时，重启后会再处理一次；`commit_interval` 越长，可能重复的消息越多。

所以处理函数必须能重复执行（幂等），比如按订单号判断邮件是否已经发过。

## 失败处理

```text
处理失败 ──▶ 原地重试（attempts 次，间隔 backoff 翻倍）
          ──▶ 重试 topic 第 1 档（等到写入时间 + delay，处理 1 次）
          ──▶ ……第 N 档
          ──▶ 死信 topic（没有死信时丢弃）
```

- 处理函数返回 `Permanent(err)` 时跳过所有重试，直接进死信；panic 当作一次失败。
- 原地重试期间这个分区停在这条消息上；转到重试 topic 后分区继续往下处理，所以重试的消息会排到后面的消息之后。
- 写入重试 topic、死信 topic 失败时按退避（1 秒起，最多 1 分钟）一直重试，写进去之前原消息不提交，分区停在这条消息上。
- 处理函数收到的 `Topic`、`Partition`、`Position`、`Time` 始终是原消息的，在重试 topic 里也一样。

转到重试 topic、死信 topic 的消息带着这些 header，处理函数收到的 `Headers` 里没有它们：

| header | 内容 | 重试 | 死信 |
| --- | --- | --- | --- |
| `mqueue.topic` | 原消息的 topic | 有 | 有 |
| `mqueue.partition` | 原消息的分区号 | 有 | 有 |
| `mqueue.position` | 原消息的位置 | 有 | 有 |
| `mqueue.time` | 原消息的时间，RFC 3339，带纳秒 | 有 | 有 |
| `mqueue.attempts` | 到转走时一共处理了几次 | 有 | 有 |
| `mqueue.consumer` | 转进死信的消费者名 | | 有 |
| `mqueue.error` | 最后一次的错误信息，最多 1KB | | 有 |
| `x-tenant-id` | 发送时的租户 ID，有才写；和 HTTP 请求头、日志字段同名 | 有 | 有 |

重试、死信记录本身的时间戳是写入的时间，重试按它计算到期时间，Kafka 按它判断过期。

## 死信

每个有死信 topic 的消费者在死信 topic 上有一个游标，即消费组 `<消费者名>.dead_letter`（`DeadLetterGroup`）的提交位置：游标之前的死信已经处理过（重新处理或跳过），之后的还没处理。在 drugox 应用里用 `queue dead-letter` 命令查看、处理（见 [app](../app/README.md#queue-命令)）：

```bash
queue dead-letter list                                              # 各消费者每个分区还没处理的死信条数
queue dead-letter show order_send_email --limit 20                  # 还没处理的前 20 条
queue dead-letter show order_send_email --partition 2 --position 41 # 查看一条，处理过的也能查
queue dead-letter replay order_send_email --limit 1                 # 先重新处理一条看看
queue dead-letter replay order_send_email --all
queue dead-letter skip order_send_email --partition 2 --limit 1
```

- 重新处理（`replay`，`Manager.ReplayDeadLetters`）把死信写到消费者的第一个重试 topic，由运行中的消费者按重试的流程处理：过了这一档的延迟后处理一次，失败时按剩下的档位重试，最后还失败就再进死信。header、租户 ID、原消息的 topic 和位置都保留，处理次数接着累加。
- 没有重试 topic 的消费者不能重新处理：死信只写回这个消费者自己的 topic，不写回原 topic，否则订阅原 topic 的其他消费者会再处理一遍。要重新处理的消费者在 `retry` 里至少配一档。
- 跳过（`skip`，`Manager.SkipDeadLetters`）只移动游标，不处理。
- 都按分区、位置的顺序处理，`--limit` 是总条数，`--partition` 只处理这些分区；必须写 `--all` 或 `--limit`，避免一不小心处理了全部。处理过程中新进来的死信留到下一次。
- 每写完一批（100 条）才把游标移到这批的最后一条：中途出错或按 Ctrl-C 时，移过游标的不会再处理，出错的那一批下次重新处理，可能重复写入，处理函数要幂等。
- 死信不删除：处理过的还留在死信 topic 里，按 `retention` 过期删除。死信 topic 的保留时间不要写 `0`（永久），写一个够排查问题的时间，如 `720h`。
- 命令不运行消费者，消费者运行时也可以执行；重新处理的死信要等消费者运行时才会被处理。

## 提交和停止

每个分区里的消息串行处理，处理完的位置按 `commit_interval` 提交：为 0 时每条立即提交；否则到时间才提交，没有新消息时到时间也会提交。

`Run` 的 ctx 结束后不再读新消息。处理函数收到的 ctx 不随之取消，只带 `handle_timeout` 的截止时间，正在处理的消息处理完、提交后 `Run` 才返回。正在等原地重试的间隔或重试 topic 的延迟时，这条消息不提交，下次重新处理。

一个消费者出错（比如读后端失败）时，`Run` 停止所有消费者，返回错误。

## 租户和日志

发送时 ctx 里的租户 ID（`mtenant.WithID`）写进 `x-tenant-id` header（`mtenant.Key`，和 HTTP 请求头、日志字段同名），处理时放回处理函数的 ctx，`mtenant.IDFromContext` 能取到。

处理函数的 ctx 里用 `mlog.WithAttrs` 加了 `consumer`、`topic`、`partition`、`position`、`attempt`，消息带着租户 ID 时还有 `x-tenant-id`，用 `logger.InfoContext(ctx, ...)` 记的日志都带着它们。本包记的处理失败、转到重试 topic 和死信的日志也带着 `x-tenant-id`。本包记的日志：

| 消息 | 级别 | 时机 |
| --- | --- | --- |
| `consumer started`、`consumer stopped` | info | 消费者开始、停止 |
| `consumer failed` | error | 消费者出错退出 |
| `message handling failed` | warn | 处理函数返回错误，带 `attempt`、`error` |
| `handler panicked` | error | 处理函数 panic，带调用栈 |
| `message moved to retry topic` | warn | 转到重试 topic，带 `retry_topic`、`retry_partition`、`retry_position` |
| `message moved to dead letter topic` | error | 转进死信，带 `dead_letter_topic`、`dead_letter_partition`、`dead_letter_position` |
| `message dropped` | error | 没有死信，丢弃 |
| `forward message failed, retrying` | error | 写入重试 topic、死信 topic 失败 |
| `commit failed` | warn | 提交位置失败，下次再提交 |
| `dead letters replayed`、`dead letters skipped` | info | 重新处理、跳过了死信，带 `consumer`、`count` 和每个分区的条数、游标；中途出错时是 error，带 `error` |

## 驱动

驱动实现 `Conn` 和 `Claim`，在 `init()` 里用 `Register` 注册，以空导入启用。驱动只负责读写和消费组，分区计算、重试、死信、header 都由 `mqueue` 完成：

| 方法 | 约定 |
| --- | --- |
| `Conn.Publish` | 按记录里的 topic、分区写入，全部持久化后填好每条记录的 `Position`（和读出时一样），返回 nil |
| `Conn.Consume` | 按消费组分配分区，每分到一个分区在新 goroutine 里调用一次 `ClaimFunc`；分区被收回时取消它的 ctx，等它返回后才交给别人 |
| `Claim.Next` | 按顺序返回下一条记录，没有时阻塞到有新记录或 ctx 结束 |
| `Claim.Commit` | 提交到这个位置（含），下次从它之后开始读 |
| `Conn.Topics`、`CreateTopics`、`Lag` | 查询、创建 topic，查询积压；不负责建 topic 的驱动返回 `ErrUnsupported` |
| `Conn.Read` | 不加入消费组，读一个分区里从某个位置（含）开始的最多 n 条，位置为空或已删除时从最早一条开始；读到末尾就返回，不等新记录 |
| `Conn.CommitOffset` | 不加入消费组，设置消费组在一个分区上的提交位置（含）；只用于没有成员在运行的消费组，如死信的游标 |

位置的格式由驱动决定，同一个分区里后写入的更大即可。驱动用一致性测试验证：

```go
func TestConformance(t *testing.T) {
	mqueuetest.Run(t, mqueuetest.Backend{
		Driver:  "database",
		Options: func(t *testing.T) map[string]any { return map[string]any{"group": "queue"} },
		Env:     func(t *testing.T) mqueue.Env { return mqueue.Env{DB: newTestDB(t)} },
	})
}
```

## database 驱动

`mqueue/database` 把消息、消费组的位置和成员都存在 `mdb` 管理的数据库里，不需要别的服务。支持 SQLite、MySQL（8.0 及以上）、PostgreSQL、SQL Server（2016 及以上）和 Oracle（12.2 及以上）。SQLite 适合单机部署；其他数据库上多台机器的进程可以一起发送、消费。

```go
import _ "github.com/qq1060656096/drugox/mqueue/database"
```

```yaml
database:
  queue:                         # 给队列单独一个分组，SQLite 是单独一个文件
    default:
      driver: sqlite
      dsn: var/queue.db?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL
queue:
  connections:
    default:
      driver: database
      group: queue
```

| 参数 | 说明 |
| --- | --- |
| `group` | `mdb` 的分组名，必填 |
| `conn` | 分组里的连接名，默认 `default` |
| `poll_interval` | 多久检查一次别的进程发送的新消息，默认 `200ms` |
| `heartbeat_interval` | 消费组成员续期、检查分配的间隔，默认 `1s`，实际不超过 `session_timeout` 的三分之一 |
| `cleanup_interval` | 多久按保留时间删除一次旧消息，默认 `1m` |

**SQLite 的要求**：DSN 必须开 WAL（`_journal_mode=WAL`，读不挡写）、设 busy timeout（`_busy_timeout=5000`，多个进程写同一个文件时排队等待）、`_synchronous=FULL`（断电不丢已提交的事务），打开连接时检查，不满足时报错并说明怎么改。SQLite 只能在一台机器上使用，库文件不要放在 NFS 等网络文件系统上；底层是 mattn/go-sqlite3，需要 cgo。

**MySQL**：DSN 不用加参数，队列的表可以和业务表在同一个库里，也可以单独一个分组：

```yaml
database:
  queue:
    default:
      driver: mysql
      dsn: app:secret@tcp(127.0.0.1:3306)/app_queue
```

`sql_mode` 必须是严格模式（`STRICT_TRANS_TABLES`，5.7 起默认就是），否则太长的消息会被截断后写入，打开连接时检查。key、内容、header 各不超过 16 MiB；一次 `Publish` 的记录按 1 MiB 左右分成多条 INSERT，一条消息还受 `max_allowed_packet` 限制。`Publish` 返回 nil 时事务已经提交，断电后丢不丢由 MySQL 的 `innodb_flush_log_at_trx_commit`、`sync_binlog` 决定，都是 1（默认）时不丢。

**PostgreSQL**：app 只自带 mdb 的 mysql 驱动，用 PostgreSQL 时项目要空导入 mdb 的 postgres 驱动。mdb 里 PostgreSQL 的库是 schema，队列的表建在 DSN 的 `search_path` 指定的 schema 里（不写时是 `public`），可以和业务表在一起，也可以单独一个分组：

```go
import _ "github.com/qq1060656096/drugox/mdb/postgres"
```

```yaml
database:
  queue:
    default:
      driver: postgres
      dsn: postgres://app:secret@127.0.0.1:5432/app?sslmode=disable&search_path=queue
```

发送和提交位置的事务固定用 READ COMMITTED，不受服务器 `default_transaction_isolation` 的影响：在 REPEATABLE READ、SERIALIZABLE 下，同时往一个分区发送的事务会报 `could not serialize access`。`synchronous_commit` 不能是 `off`，否则数据库崩溃时可能丢掉 `Publish` 已经返回 nil 的消息，打开连接时检查。key、内容、header 是 BYTEA，各不超过 1 GiB；一次 `Publish` 的记录同样按 1 MiB 左右分成多条 INSERT。

**SQL Server**：要空导入 mdb 的 sqlserver 驱动（app 只自带 mysql），需要 SQL Server 2016 及以上。队列的表建在连接的默认 schema 里（一般是 `dbo`），可以和业务表在同一个库里，也可以单独一个分组：

```go
import _ "github.com/qq1060656096/drugox/mdb/sqlserver"
```

```yaml
database:
  queue:
    default:
      driver: sqlserver
      dsn: sqlserver://app:secret@127.0.0.1:1433?database=app_queue
```

库的 `DELAYED_DURABILITY` 不能是 `FORCED`，否则数据库崩溃时可能丢掉 `Publish` 已经返回 nil 的消息；连接的 `NOCOUNT` 要是关的（默认就是，服务器的 `user options` 含 512 时会打开），驱动靠语句影响的行数判断分区在不在、旧消息删完没有。两项都在打开连接时检查。事务用默认的 READ COMMITTED，库的 `READ_COMMITTED_SNAPSHOT` 开不开都可以。名字列是 NVARCHAR，消费组名的列是 128 个字符（聚集索引的键最长 900 字节）；key、内容、header 是 VARBINARY(MAX)，各不超过 2 GiB；一次 `Publish` 的记录同样按 1 MiB 左右分成多条 INSERT。

**Oracle**：要空导入 mdb 的 oracle 驱动（app 只自带 mysql），需要 Oracle 12.2 及以上。mdb 的 oracle 驱动基于 godror，需要 cgo，运行的机器上要装 Oracle Instant Client。mdb 里 Oracle 的库是 schema，队列的表建在连接的当前 schema 里：登录用户自己的 schema，或 DSN 的 `alterSession` 设的 `CURRENT_SCHEMA`：

```go
import _ "github.com/qq1060656096/drugox/mdb/oracle"
```

```yaml
database:
  queue:
    default:
      driver: oracle
      dsn: user="app" password="secret" connectString="127.0.0.1:1521/FREEPDB1"
```

会话的 `COMMIT_WAIT` 不能是 `NOWAIT`，否则数据库崩溃时可能丢掉 `Publish` 已经返回 nil 的消息。打开连接时从 `V$PARAMETER` 检查，账号没有查它的权限时（一般的应用账号都没有）不检查。事务用默认的 READ COMMITTED。没有 `ON CONFLICT`，插入或更新用 MERGE，放在 PL/SQL 块里：同时插入同一个主键时后一个报 `ORA-00001`，块里再执行一次 MERGE，不把错误返回。表名、列名不加引号，Oracle 存成大写；key、内容、header 是 BLOB。Oracle 把长度为 0 的值存成 NULL，所以内容为空（`[]byte{}`）的消息读出来是没有内容（nil）；一次 `Publish` 的记录同样按 1 MiB 左右分成多条 INSERT（`INSERT ALL`）。

**建表**：表由项目的迁移建。在队列所在的分组里加一个迁移，模块写 `mqueue`，内容是 `database.Schema("mysql")`（或 `"sqlite"`、`"postgres"`、`"sqlserver"`、`"oracle"`）返回的 SQL（即 `mqueue/database/schema/<数据库>.sql`），用 `migrate up` 执行：

```bash
drugox migrate new mqueue create_mqueue_tables --group queue --driver mysql
```

表建好后用 `Manager.CreateTopics`（`queue topic create`）建 topic。表没建时会报错提示先加迁移。

| 表 | 内容 |
| --- | --- |
| `mqueue_partitions` | 每个 topic 的每个分区一行，`next_seq` 是下一条记录的序号 |
| `mqueue_records` | 记录，序号在分区里从 0 开始连续编号 |
| `mqueue_offsets` | 消费组提交的位置 |
| `mqueue_members` | 消费组的成员，按心跳续期 |
| `mqueue_claims` | 分区锁，一个消费组的一个分区同一时间只被一个成员持有 |

**工作方式**：

- 发送：一次 `Publish` 是一个事务，按分区取一段连续的序号再插入，分区不存在时整个回滚；成功后返回的位置就是序号。
- 消费组：每个消费者实例是一个成员，按心跳续期；所有成员按同样的规则（Kafka 的 RoundRobinAssignor）计算分配，不需要选主。分区锁保证一个分区同一时间只有一个实例处理，提交位置时检查锁还是自己的。
- 重新分配：实例增减后最多一到两个心跳间隔完成；进程直接挂掉时，它的分区要等锁过期（`session_timeout`）后才被接手。
- 时钟：成员和锁的过期时间用数据库的时钟。SQLite 直接用本机时钟；其他数据库上各机器的时钟可能有偏差，每 30 秒查一次数据库的时间，记下和本机时钟的差。
- 读取：本进程发送的消息立即唤醒；别的进程发送的消息最多晚 `poll_interval` 被读到。
- 保留时间：有消费者在运行时按 `cleanup_interval` 删除超过 `retention` 的消息，从分区前面开始删，不管有没有被消费，和 Kafka 一样。

## kafka 驱动

`mqueue/kafka` 用 [franz-go](https://github.com/twmb/franz-go) 连接 Kafka（3.x 及以上）。位置就是 Kafka 的 offset，消费者就是 Kafka 的消费组，可以用 Kafka 自带的工具（如 `kafka-consumer-groups.sh`）查看。app 只自带 database 驱动，用 Kafka 的项目要空导入本包：

```go
import _ "github.com/qq1060656096/drugox/mqueue/kafka"
```

```yaml
queue:
  connections:
    default:
      driver: kafka
      brokers: [127.0.0.1:9092]  # broker 地址，必填；也可以写成逗号分隔的字符串，如 ${KAFKA_BROKERS}
      client_id: drugox          # 发给 broker 的客户端 ID，默认 drugox
      username: app              # SASL 用户名，不填时不认证
      password: ${KAFKA_PASSWORD}
      sasl_mechanism: plain      # plain（默认）、scram-sha-256 或 scram-sha-512
      tls: true                  # 用 TLS 连接，按系统的根证书校验，默认 false
      create_topics: false       # 为 true 时 queue topic create 建 topic，给测试和本地开发用，默认 false
```

PLAIN 把密码原样发给 broker，要和 `tls` 一起用。

**topic**：由运维建，分区数要和配置一致，启动消费者时检查；保留时间、副本数由 topic 自己的配置决定，配置里的 `retention` 不使用。`create_topics` 为 true 时，`queue topic create` 按配置的分区数建还不存在的 topic，副本数和保留时间用 broker 的默认值；为 false（默认）时返回 `ErrUnsupported`，`queue topic create` 命令跳过这样的连接，只检查它的 topic，见 [app](../app/README.md#queue-命令)。

**怎么工作**：

- 发送：一个连接共用一个生产者，分区由 `mqueue` 算好，开着幂等写入，等所有 ISR 副本确认（`acks=all`）后 `Publish` 才返回。一次 `Publish` 的多条消息出错时可能已经写进去一部分。位置是 offset 的十进制字符串，时间截到毫秒。单条消息受 broker 的 `message.max.bytes` 限制（默认约 1 MiB）。
- 消费组：每个消费者实例是 Kafka 消费组的一个成员，经典协议，分配用 franz-go 默认的 cooperative-sticky，不自动提交。`session_timeout` 对应 `session.timeout.ms`，要在 broker 允许的范围内（默认 6 秒到 30 分钟），否则启动时报错。
- 重新分配：poll 到的消息交给各分区后才允许 rebalance；分区被收回时先停止处理、等正在处理的消息处理完并提交，才把分区交出去，所以 `handle_timeout` 要小于 rebalance 超时（60 秒）。
- 读取：一个分区读出来还没处理的消息攒到 100 条时暂停拉取这个分区，降到 50 条时恢复，在等重试延迟的分区不会把消息都读进内存。
- 死信：查看死信不加入消费组，用一个只读那个分区的临时客户端；跳过、重新处理时用管理接口移动游标，消费组里有成员在运行时 broker 会拒绝。

## 和 Drupal 的对应关系

| Drupal | mqueue |
| --- | --- |
| `\Drupal::queue('name')` | `Manager.Topic("name")` |
| `QueueInterface::createItem($data)`，返回 item ID | `Topic.Publish`、`Topic.PublishJSON`，返回分区和位置（`PublishResult`） |
| `@QueueWorker` 插件 | `Consumer` |
| `QueueWorkerInterface::processItem($data)` | `Handler` |
| `claimItem`、`deleteItem`、`releaseItem` | 自动完成：处理成功后提交位置 |
| `RequeueException` | 处理函数返回错误，原地重试 |
| `DelayedRequeueException` | 重试 topic（`retry` 里的 `delay`） |
| `SuspendQueueException` | 不做，下游不可用时返回错误，靠重试和死信 |
| cron 里处理队列（`@QueueWorker` 的 `cron`） | 常驻进程运行 `Run`（`queue consumer run` 命令） |
| `drush queue:run` | `queue consumer run` |
| `drush queue:list` | `queue topic list`、`queue consumer lag` |
| `DatabaseQueue`（`queue` 表） | `database` 驱动 |

Drupal 的一个队列只有一个 worker，消息处理完就删除；这里一个 topic 可以有多个消费者，各收一份，消息按 `retention` 保留。

## 不做的事

| 事情 | 说明 |
| --- | --- |
| 去重 | 发送和处理的重复都由业务处理，处理函数要幂等 |
| 自动建 topic | Kafka 由运维建（测试时可以打开 `create_topics`），数据库用 `queue topic create` |
| topic 前缀 | 配置里的名字就是实际名字，多个环境用不同的连接或库 |
| 业务延迟消息 | 只有重试 topic 有延迟 |
| 优先级 | 不同优先级用不同的 topic 和消费者 |
| 事务、恰好一次 | 至少一次加幂等 |
| 跨分区的顺序 | 只保证同一个 key（同一个分区）内有序 |
| 手动删除死信 | 死信只按保留时间删除，`skip` 只移动游标 |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrUnknownDriver` | 配置里的驱动没有注册 |
| `ErrInvalidConsumer` | 消费者定义不合法，或者和配置对不上 |
| `ErrTopicNotFound` | topic 没有在配置里声明 |
| `ErrReservedTopic` | 发送到重试 topic、死信 topic |
| `ErrConsumerNotFound` | 没有注册这个消费者 |
| `ErrNoDeadLetterTopic` | 查看、处理死信时，消费者没有死信 topic |
| `ErrDeadLetterNotFound` | 死信 topic 的这个分区里没有这个位置的死信 |
| `ErrConnNotFound` | 没有这个连接，或者它没有被任何 topic 用到 |
| `ErrTopicMismatch` | 后端里的 topic 不存在，或者分区数和配置不一致 |
| `ErrMessageTooLarge` | 消息超过 `MaxMessageBytes` |
| `ErrReservedHeader` | 消息的 header 以 `mqueue.` 开头，或者是 `x-tenant-id` |
| `ErrUnsupported` | 驱动不支持这个操作，如没有打开 `create_topics` 的 Kafka 驱动建 topic |

配置错误（`Config.Validate`）一次返回所有问题，每条带配置路径，如 `queue.consumers.order_send_email.dead_letter_topic: required`。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `New(cfg, env, consumers, opts...)` | 校验配置和消费者，创建连接 |
| `(*Manager) Topic(name)`、`MustTopic(name)` | 取用来发送的 topic |
| `(*Manager) Run(ctx, names...)` | 运行消费者，`names` 为空时运行全部 |
| `(*Manager) CheckTopics(ctx, names...)` | 检查 topic 存在、分区数一致 |
| `(*Manager) Topics(ctx)`、`CreateTopics(ctx)` | 列出、创建 topic |
| `(*Manager) Lag(ctx, consumer)` | 消费者在各分区上的积压 |
| `(*Manager) DeadLetterLag(ctx, consumer)`、`DeadLetters(ctx, consumer, filter)`、`DeadLetter(ctx, consumer, partition, position)` | 还没处理的死信条数、还没处理的死信、按位置查一条死信 |
| `(*Manager) ReplayDeadLetters(ctx, consumer, filter)`、`SkipDeadLetters(ctx, consumer, filter)` | 重新处理、跳过还没处理的死信 |
| `(*Manager) Consumers()`、`ConsumerTopics(name)`、`ConsumerInfos()` | 消费者名、消费者用到的 topic、每个消费者的连接和各类 topic |
| `(*Manager) Conn(name)` | 直接取连接，给命令行工具用 |
| `(*Manager) Close()` | 关闭所有连接 |
| `(*Topic) Publish(ctx, msgs...)`、`PublishJSON(ctx, key, v)` | 同步发送，返回每条消息的分区和位置（`PublishResult`） |
| `Permanent(err)`、`IsPermanent(err)` | 标记、判断不用重试的错误 |
| `Register(name, factory)`、`Drivers()`、`DecodeOptions` | 驱动注册和参数解码 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mqueue
```

## 测试

```bash
go test ./mqueue/...
```

`mqueue/database` 的测试跑同一套一致性测试，另外测试分区锁过期后被接手、锁被抢走后不能提交、成员被判过期后重新加入、按保留时间删除，以及两个连接池同时读写同一个库。默认只在 SQLite 上跑，SQLite 是本地文件，不需要外部服务。加 `-tags integration` 并设置 `DRUGOX_TEST_MYSQL_DSN` 时，这些测试在 MySQL 上再跑一遍，每个测试建一个临时库，另外测试 `sql_mode` 不是严格模式时报错、太长的消息被拒绝、用数据库的时钟。设置 `DRUGOX_TEST_POSTGRES_DSN` 时在 PostgreSQL 上再跑一遍，每个测试建一个临时 schema，另外测试 `synchronous_commit` 是 `off` 时报错、服务器默认 REPEATABLE READ 时多个连接同时往一个分区发送仍然成功、用数据库的时钟。设置 `DRUGOX_TEST_SQLSERVER_DSN` 时在 SQL Server 上再跑一遍，每个测试建一个临时库，另外测试 `DELAYED_DURABILITY` 是 `FORCED`、`NOCOUNT` 打开时报错，多个连接同时建同一个 topic、提交同一个位置、往同一个分区发送时不死锁、不报主键冲突（`READ_COMMITTED_SNAPSHOT` 开、关各跑一遍），发送的事务被取消后连接还能接着用，以及用数据库的时钟。设置 `DRUGOX_TEST_ORACLE_DSN` 时在 Oracle 上再跑一遍，每个测试建一个临时 schema（不能登录的用户），另外测试 `COMMIT_WAIT` 是 `NOWAIT` 时报错、普通应用账号查不了 `V$PARAMETER` 时照常收发、超过 32 KiB 的 key 和内容、多个连接同时建同一个 topic、提交同一个位置、往同一个分区发送时不报主键冲突，以及用数据库的时钟。DSN 的账号要能建、删用户；godror 要能找到 Instant Client，不在默认位置时在 DSN 里加 `libDir`。Oracle Free 默认的 `processes` 是 200，并行的一致性测试一下子建很多连接时监听会报 `ORA-12516`，测试库先调大（`ALTER SYSTEM SET processes=1000 SCOPE=SPFILE` 后重启）。在 macOS（ARM64）上 Instant Client 23.3 一连接就崩溃，用 23.26 及以上：

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/' go test -tags integration ./mqueue/database/
DRUGOX_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable' go test -tags integration ./mqueue/database/
DRUGOX_TEST_SQLSERVER_DSN='sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable' go test -tags integration ./mqueue/database/
DRUGOX_TEST_ORACLE_DSN='user="system" password="secret" connectString="127.0.0.1:1521/FREEPDB1"' go test -tags integration ./mqueue/database/
```

`mqueue/kafka` 的测试也跑这套一致性测试，另外测试连接参数、默认不建 topic、查 topic 不用缓存的元数据（别处加了分区马上查得到）、SASL 认证、暂停和恢复拉取时不丢不重、前面的消息被删掉后的读取和积压、不能重试的错误和处理函数出错时停止消费。默认跑在 franz-go 自带的进程内 Kafka（kfake）上，不需要外部服务，每个测试起一个。加 `-tags integration` 并设置 `DRUGOX_TEST_KAFKA_BROKERS` 时，一致性测试和查 topic 的测试在真的 Kafka 上再跑一遍，结束后删掉这次测试建的 topic 和消费组：

```bash
DRUGOX_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test -tags integration ./mqueue/kafka/
```

`mqueue_test` 用测试驱动 `memory`（`internal/mqueuetest`）跑一致性测试，验证分区、提交、重试、死信、停止等处理逻辑；`run_test.go` 用模拟出错的驱动测试写入失败、panic、超时。`Example` 带 `// Output:`，会作为测试运行。
