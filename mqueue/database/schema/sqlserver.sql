-- mqueue database 驱动在 SQL Server 上的表，由 Schema("sqlserver") 返回。放进项目迁移目录里队列所在分组的一个迁移文件，
-- 模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- 需要 SQL Server 2016 及以上，表建在连接的默认 schema 里（一般是 dbo）。
-- 时间列：ts 是 Unix 纳秒，expires_at、updated_at 是 Unix 毫秒（数据库的时钟）。
-- 名字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，和列的类型一样时才能直接走索引，不用逐行转换。
-- 排序规则用 Latin1_General_100_BIN2：按字符编码比较，和 SQLite 一样区分大小写。
-- 聚集索引的键最长 900 字节，NVARCHAR 一个字符两个字节，所以消费组名列是 128 个字符（消费组名最长 76 个字符，
-- 即消费者名的 64 个字符加上 .dead_letter），topic 名最长 249 个字符。
-- key、内容、header 是 VARBINARY(MAX)，各不超过 2 GiB。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入。next_seq 是下一条记录的序号，发送时在事务里加上。
CREATE TABLE mqueue_partitions (
    topic    NVARCHAR(255) COLLATE Latin1_General_100_BIN2 NOT NULL,
    part     INT    NOT NULL,
    next_seq BIGINT NOT NULL,
    PRIMARY KEY (topic, part)
);

-- 记录：seq 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic     NVARCHAR(255) COLLATE Latin1_General_100_BIN2 NOT NULL,
    part      INT            NOT NULL,
    seq       BIGINT         NOT NULL,
    msg_key   VARBINARY(MAX) NOT NULL,
    msg_value VARBINARY(MAX),
    headers   VARBINARY(MAX),
    ts        BIGINT         NOT NULL,
    PRIMARY KEY (topic, part, seq)
);

-- 消费组提交的位置：next_seq 是下次从哪个序号开始读，即已处理的最后一条的序号加 1。
CREATE TABLE mqueue_offsets (
    group_id   NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    topic      NVARCHAR(255) COLLATE Latin1_General_100_BIN2 NOT NULL,
    part       INT    NOT NULL,
    next_seq   BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

-- 消费组成员：每个运行中的消费者实例一行，按心跳续期，过期的成员由其他成员删除。topics 是订阅的 topic，逗号分隔。
-- client 是主机名和进程号。
CREATE TABLE mqueue_members (
    group_id   NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    member_id  NVARCHAR(64)  COLLATE Latin1_General_100_BIN2 NOT NULL,
    client     NVARCHAR(MAX) NOT NULL,
    topics     NVARCHAR(MAX) COLLATE Latin1_General_100_BIN2 NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY (group_id, member_id)
);

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，按心跳续期，过期后其他成员可以抢占。
-- 按成员续期、释放时走 member 索引，只锁这个成员的行。
CREATE TABLE mqueue_claims (
    group_id   NVARCHAR(128) COLLATE Latin1_General_100_BIN2 NOT NULL,
    topic      NVARCHAR(255) COLLATE Latin1_General_100_BIN2 NOT NULL,
    part       INT    NOT NULL,
    member_id  NVARCHAR(64)  COLLATE Latin1_General_100_BIN2 NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

CREATE INDEX mqueue_claims_member ON mqueue_claims (group_id, member_id);
