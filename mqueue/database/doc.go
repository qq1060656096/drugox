// Package database 是 mqueue 的数据库后端：消息、消费组提交的位置都存在 database 段里的一个库里，
// 支持 SQLite、MySQL、PostgreSQL、SQL Server、Oracle。导入本包时注册驱动 database，app 已经导入。
// 没有 Kafka 的项目用它就能收发消息；以后换成 Kafka 只改配置，代码不动。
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
// queue consumer create，再启动应用和 queue consumer run；表还没建时这些命令报错，提示先执行迁移。
// queue topic create、queue consumer create 加 --print-sql 时只打印要执行的 SQL（见 mqueue.SQLPrinter），交给 DBA 执行，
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
// # 和 Kafka 的差别
//
// 消费组、分区、offset、提交的位置都和 Kafka 的含义一样，mqueue 的一致性测试在两种后端上都跑。不同的地方：
//
//   - 本进程发送的消息马上被读到；别的进程发送的最多晚 poll_interval。
//   - 消费组的成员每隔 session_timeout 的三分之一续期一次，处理函数运行时照样续期；超过 session_timeout 没续期的成员
//     算挂了，它的分区交给别的成员。分区按成员轮流分配（同 Kafka 的 RoundRobinAssignor），成员增减后重新分配，
//     一个分区交给新成员之前先等原来的成员交出来，最多等到它的锁过期。
//   - 保留时间不存在库里，直接按配置执行：任何一个运行着消费者的进程每分钟清一次所在连接上声明的所有 topic
//     （包括死信 topic 和没有人订阅的），从分区前面开始删掉超过 retention 的消息，不管有没有被消费；retention 为 0 的不删。
//     没有消费者在运行时不删。queue topic list 的 ACTUAL_RETENTION 写 -。
//   - 一个 topic 有几个分区由 mqueue_partitions 里的行决定，建好后 queue topic create 不再改；要加分区由 DBA 插入行。
package database
