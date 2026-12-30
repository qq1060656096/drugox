// Package database 是 mqueue 的数据库后端：消息、消费组提交的位置都存在 database 段里的一个库里，
// 支持 SQLite、MySQL、PostgreSQL、SQL Server、Oracle。导入本包时注册驱动 database，app 已经导入。
// 没有 Kafka 的项目用它就能收发消息；以后换成 Kafka 只改配置，代码不动，但库里没处理的消息和死信不会搬过去，
// 先处理完再换，步骤见仓库里 docs/guides/deploy.md 的“更换队列后端”。
//
// # 配置
//
// connection 块里除了 driver 还有三项，都必填：
//
//	queue:
//	  - name: main
//	    connection:
//	      driver: database
//	      database_group: default       # 用 database 段的哪个分组
//	      database_connection: default  # 用这个分组里的哪个库
//	      poll_interval: 200ms          # 多久看一次有没有新消息，大于 0
//
// 生产者只有 name 和 delivery_timeout，没有 acks 这类 Kafka 的参数，写了就是不支持的项。
// topic 名、消费组 ID 只能有字母、数字、'.'、'_'、'-'（和 Kafka 的 topic 名一样，换后端时不用改），
// topic 名最长 249 个字符，消费组 ID 最长 128 个字符。
//
// # 表和迁移
//
// 队列用五张表：mqueue_partitions（每个 topic 的每个分区一行，记着下一条的 offset）、mqueue_records（消息）、
// mqueue_offsets（消费组提交的位置）、mqueue_members（消费组成员）、mqueue_claims（分区锁）。
// 建表的 SQL 由 Schema 返回，放进项目迁移目录里 database_group 那个分组的一个迁移文件，模块写 mqueue：
//
//	drugox migrate new mqueue create_mqueue_tables --group default --driver sqlite
//
// 把 Schema("sqlite") 的内容写进生成的文件，用 migrate up 执行。部署的顺序是 migrate up、queue topic create、
// queue consumer create，再启动应用和 queue consumer run；表还没建时返回 *MissingTablesError，这些命令报错，提示先执行迁移。
// queue topic create、queue consumer create 加 --dry-run 时只打印要执行的 SQL（见 mqueue.SQLPrinter），交给 DBA 执行，
// 可以重复执行；起始位置在执行的那一刻才算。
//
// # 数据库的设置
//
// 有些设置会让已经返回成功的消息在数据库崩溃后丢失或被截断，不满足时报错并说明怎么改：
//
//	SQLite      DSN 要带 _journal_mode=WAL、_busy_timeout（如 5000）、_synchronous=FULL，创建队列时就检查
//	MySQL       sql_mode 要是严格模式（STRICT_TRANS_TABLES），否则超长的消息被截断后写入
//	PostgreSQL  synchronous_commit 不可以是 off；事务隔离级别由驱动固定为 READ COMMITTED
//	SQL Server  库的 DELAYED_DURABILITY 不可以是 FORCED；连接的 NOCOUNT 要是关的
//	Oracle      COMMIT_WAIT 不可以是 NOWAIT；账号读不了 V$PARAMETER 时不检查
//
// 除了 SQLite，其他数据库的设置和队列的表在第一次用到这个库时检查（创建队列时不连数据库）。
// 多台机器的进程连同一个库时，过期时间、消息的写入时间用数据库的时钟，各机器的时钟有偏差也不影响。
//
// # 消费组
//
// 消费组的规则和 Kafka 一样，只是没有 broker 上的协调者：成员记在 mqueue_members 里，每个成员按同样的规则算出整组的分配，
// mqueue_claims 里的分区锁保证一个分区同一时间只交给一个成员。
//
//   - 每次 Consume 是一个成员，每隔 session_timeout 的三分之一续期一次，处理函数运行时照样续期；
//     超过 session_timeout 没续期的成员算挂了，它的分区交给别的成员。
//   - 分区按粘性分配（同 Kafka 的 cooperative-sticky）：分区尽量留在现在持有它的成员手里，成员增减时只挪为了均衡必须挪的，
//     订阅相同的成员分到的分区数最多差一个；没被挪的分区照常处理。
//   - 成员每秒看一次成员表（session_timeout 不到 3 秒时按续期的间隔）：有成员加入、退出或过期，最多一秒后重新分配，不用等续期。
//   - 交出分区时先停止处理，等处理函数返回、做完最后一次提交再交给新成员。过了 rebalance timeout
//     （handle_timeout 加 10 秒，至少 1 分钟）处理函数还没返回时先放掉这个分区的锁，同 Kafka 上交出分区超时的成员被踢出消费组；
//     这个处理函数之后的提交会被拒绝。
//
// # 数据库不应答
//
// 连接还在、但数据库一直不应答时（如中间的代理、数据库挂起），没有时间限制的语句既不出错也不返回。消费者续期、看有没有新消息、
// 取消息、提交位置每次最多等 5 秒（session_timeout 不到 15 秒时是它的三分之一，至少 1 秒），过了记一条 warn 日志
// （no response from the database within 5s），换一个连接再试。续期一直失败，过了 session_timeout 就停止处理手上的分区，
// 恢复后重新加入、从提交过的位置接着处理。取消息时一次读 100 条，读不完时减半，不会因为消息大一直超时。
//
// 处理函数自己的语句不受影响，它们的时间由 handle_timeout 限制。有的驱动这时不理会取消：go-mssqldb 的所有语句，
// MySQL 的 COMMIT。消费者不再等它们，但它们占着的连接要到断开才还给连接池。在 DSN 里加上读超时
// （MySQL 的 readTimeout，SQL Server 的 connection timeout），驱动到时间会自己断开。
//
// # 和 Kafka 的差别
//
// 消费组、分区、offset、提交的位置都和 Kafka 的含义一样，mqueue 的一致性测试在两种后端上都跑。不同的地方：
//
//   - 本进程发送的消息马上被读到；别的进程发送的最多晚 poll_interval。
//   - 成员加入、退出后最多晚一秒重新分配，Kafka 上是马上。交出分区超时时只放掉超时的那个分区，Kafka 上整个成员被踢出消费组。
//   - session_timeout 只要大于 0；Kafka 上要在 broker 允许的范围内（默认 6 秒到 30 分钟）。
//   - 消费组提交的位置一直保留；Kafka 上没有成员的消费组的位置过了 offsets.retention.minutes 会被删掉。
//   - 保留时间不存在库里，直接按配置执行：任何一个运行着消费者的进程每分钟清一次所在连接上声明的所有 topic
//     （包括死信 topic 和没有人订阅的），从分区前面开始删掉超过 retention 的消息，不管有没有被消费；retention 为 0 的不删。
//     没有消费者在运行时不删。queue topic list 的 ACTUAL_RETENTION 写 -。
//   - 一个 topic 有几个分区由 mqueue_partitions 里的行决定，建好后 queue topic create 不再改；要加分区由 DBA 插入行。
package database
