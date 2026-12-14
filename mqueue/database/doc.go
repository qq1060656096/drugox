// Package database 是 mqueue 的数据库驱动，在 init() 里以 database 为名注册。消息、消费组的位置和成员都存在
// mdb 管理的数据库里，不需要别的服务。支持 SQLite、MySQL（8.0 及以上）、PostgreSQL、SQL Server（2016 及以上）
// 和 Oracle（12.2 及以上）。SQLite 适合单机部署；其他数据库上多台机器的进程可以一起发送、消费。
//
// 应用空导入本包后，queue 配置里就可以写 driver: database：
//
//	import _ "github.com/qq1060656096/drugox/mqueue/database"
//
// # 配置
//
//	database:
//	  queue:                         # 给队列单独一个分组，SQLite 是单独一个文件
//	    default:
//	      driver: sqlite
//	      dsn: var/queue.db?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL
//	queue:
//	  connections:
//	    default:
//	      driver: database
//	      group: queue               # mdb 的分组名，必填
//	      conn: default              # 分组里的连接名，默认 default
//	      poll_interval: 200ms       # 多久检查一次别的进程发送的新消息，默认 200ms
//	      heartbeat_interval: 1s     # 消费组成员续期、检查分配的间隔，默认 1s，不超过 session_timeout 的三分之一
//	      cleanup_interval: 1m       # 多久按保留时间删除一次旧消息，默认 1m
//
// SQLite 的 DSN 必须开 WAL（读不挡写）、设 busy_timeout（多个进程写同一个文件时排队等待）、synchronous=FULL
// （断电不丢已提交的事务，Publish 返回 nil 时消息已经持久化），打开连接时检查，不满足时报错并说明怎么改。
// SQLite 只能在一台机器上使用，库文件不要放在 NFS 等网络文件系统上。用 mattn/go-sqlite3，需要 cgo。
//
// MySQL 的 DSN 不用加参数，队列的表可以和业务表在同一个库里，也可以单独一个分组：
//
//	database:
//	  queue:
//	    default:
//	      driver: mysql
//	      dsn: app:secret@tcp(127.0.0.1:3306)/app_queue
//
// MySQL 的 sql_mode 必须是严格模式（STRICT_TRANS_TABLES，5.7 起默认就是），否则太长的消息会被截断后写入，
// 打开连接时检查。key、内容、header 各不超过 16 MiB；一次 Publish 的记录按 1 MiB 左右分成多条 INSERT，
// 一条消息还受 max_allowed_packet 限制。Publish 返回 nil 时事务已经提交，断电后丢不丢由 MySQL 的
// innodb_flush_log_at_trx_commit、sync_binlog 决定，都是 1（默认）时不丢。
//
// PostgreSQL 要空导入 mdb 的 postgres 驱动（app 只自带 mysql）。mdb 里 PostgreSQL 的库是 schema，
// 队列的表建在 DSN 的 search_path 指定的 schema 里，不写时是 public：
//
//	database:
//	  queue:
//	    default:
//	      driver: postgres
//	      dsn: postgres://app:secret@127.0.0.1:5432/app?sslmode=disable&search_path=queue
//
// 发送和提交位置的事务固定用 READ COMMITTED，不受服务器 default_transaction_isolation 的影响：在 REPEATABLE READ、
// SERIALIZABLE 下，同时往一个分区发送的事务会报 could not serialize access。synchronous_commit 不能是 off，
// 否则数据库崩溃时可能丢掉 Publish 已经返回 nil 的消息，打开连接时检查。key、内容、header 是 BYTEA，各不超过 1 GiB。
//
// SQL Server 要空导入 mdb 的 sqlserver 驱动，队列的表建在连接的默认 schema 里（一般是 dbo）：
//
//	database:
//	  queue:
//	    default:
//	      driver: sqlserver
//	      dsn: sqlserver://app:secret@127.0.0.1:1433?database=app_queue
//
// 库的 DELAYED_DURABILITY 不能是 FORCED，否则数据库崩溃时可能丢掉 Publish 已经返回 nil 的消息；连接的 NOCOUNT 要是关的
// （默认就是），驱动靠语句影响的行数判断分区在不在、旧消息删完没有。两项都在打开连接时检查。事务用默认的 READ COMMITTED，
// READ_COMMITTED_SNAPSHOT 开不开都可以。没有 ON CONFLICT，插入或更新用 MERGE 加 HOLDLOCK、FORCESEEK，同时插入同一个主键时
// 不报主键冲突、不死锁。名字列是 NVARCHAR，消费组名的列是 128 个字符；key、内容、header 是 VARBINARY(MAX)，各不超过 2 GiB。
//
// Oracle 要空导入 mdb 的 oracle 驱动，它基于 godror，需要 cgo，运行的机器上要装 Oracle Instant Client。
// mdb 里 Oracle 的库是 schema，队列的表建在连接的当前 schema 里：登录用户自己的，或 DSN 的 alterSession 设的 CURRENT_SCHEMA：
//
//	database:
//	  queue:
//	    default:
//	      driver: oracle
//	      dsn: user="app" password="secret" connectString="127.0.0.1:1521/FREEPDB1"
//
// 会话的 COMMIT_WAIT 不能是 NOWAIT，否则数据库崩溃时可能丢掉 Publish 已经返回 nil 的消息。打开连接时从 V$PARAMETER 检查，
// 账号没有查它的权限时（一般的应用账号都没有）不检查。事务用默认的 READ COMMITTED。没有 ON CONFLICT，插入或更新用 MERGE，
// 放在 PL/SQL 块里：同时插入同一个主键时后一个报 ORA-00001，块里再执行一次 MERGE，不把错误返回。
// 表名、列名不加引号，Oracle 存成大写；key、内容、header 是 BLOB。Oracle 把长度为 0 的值存成 NULL，
// 所以内容为空（[]byte{}）的消息读出来是没有内容（nil）。
//
// # 建表
//
// 表由项目的迁移建：在队列所在的分组（连接参数的 group）里加一个迁移，模块写 mqueue（Module），
// 内容是 Schema 返回的 SQL（本包的 schema/<数据库>.sql），用 migrate up 执行。--driver 写 sqlite、mysql、postgres、sqlserver 或 oracle：
//
//	drugox migrate new mqueue create_mqueue_tables --group queue --driver mysql
//	# 生成 migrations/queue/<序号>_<日期>_create_mqueue_tables.mqueue.mysql.sql，写入建表 SQL
//
// 表建好后，用 queue topic create --all（Manager.CreateTopics）建 topic。表没建时 Topics、CreateTopics 返回错误，提示先加迁移。
// 以后表结构变了，在 Schema 之外另给新增的迁移，已经执行过的迁移不改。
//
//	mqueue_partitions  每个 topic 的每个分区一行，next_seq 是下一条记录的序号
//	mqueue_records     记录，(topic, part, seq) 是主键，seq 在分区里从 0 开始连续编号
//	mqueue_offsets     消费组提交的位置
//	mqueue_members     消费组的成员，按心跳续期
//	mqueue_claims      分区锁，一个消费组的一个分区同一时间只被一个成员持有
//
// # 发送
//
// 一次 Publish 是一个事务：按分区给 next_seq 加上条数，拿到一段连续的序号，再插入记录。分区不存在时整个回滚。
// 同一个分区的发送在事务里排队，序号的顺序就是提交的顺序，读的时候不会跳过还没提交的记录。
// 位置是序号的十进制字符串，Publish 成功后返回给发送方。
//
// # 消费组
//
// 每次 Consume 是消费组的一个成员，在 mqueue_members 里一行，每个心跳间隔续期一次；过了 session_timeout 没续期的成员
// 被别的成员删除。所有成员按同样的规则（Kafka 的 RoundRobinAssignor）计算整个消费组的分配，只处理分给自己的分区，
// 不需要选主。分区由 mqueue_claims 里的锁保证同一时间只有一个成员处理：交出去的分区先停止处理、提交、再释放锁；
// 新分到的分区等锁释放或过期后才开始处理。锁随心跳续期，提交位置时在同一个事务里检查锁还是自己的，
// 进程停顿太久、锁已经被别人拿走时不提交。
//
// 成员变化后最多一到两个心跳间隔完成重新分配。进程直接挂掉时，它的分区要等锁过期（session_timeout）后才被别的成员接手。
//
// 成员和锁的过期时间用数据库的时钟，各进程对“过期了没有”的判断一致：SQLite 只在一台机器上，直接用本机时钟；
// 其他数据库上各机器的时钟可能有偏差，每 30 秒查一次数据库的时间，记下它和本机时钟的差，平时用本机时钟加上这个差。
//
// # 读取
//
// 每个分区按序号一次读最多 100 条。读到末尾后等待：本连接发送的消息写入后立即唤醒，别的进程发送的消息靠每 poll_interval
// 检查一次各分区的 next_seq 发现。有消费者在运行时才检查。读库出错（如 SQLite 忙）时记日志，过一个心跳间隔再试。
//
// # 保留时间
//
// 有消费者在运行时，每 cleanup_interval 删除一次超过 retention 的消息（按消息的时间），retention 为 0 的 topic 不删。
// 从分区最前面开始按序号每 1000 条一段删除，一段里一条都没过期时停止。和 Kafka 一样，保留时间不管消息有没有被消费。
package database
