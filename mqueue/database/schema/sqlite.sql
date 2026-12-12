-- mqueue database 驱动在 SQLite 上的表，由 Schema("sqlite") 返回。放进项目迁移目录里队列所在分组的一个迁移文件，
-- 模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- 时间列：ts 是 Unix 纳秒，expires_at、updated_at 是 Unix 毫秒。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入。next_seq 是下一条记录的序号，发送时在事务里加上。
CREATE TABLE mqueue_partitions (
    topic    TEXT    NOT NULL,
    part     INTEGER NOT NULL,
    next_seq INTEGER NOT NULL,
    PRIMARY KEY (topic, part)
);

-- 记录：seq 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic     TEXT    NOT NULL,
    part      INTEGER NOT NULL,
    seq       INTEGER NOT NULL,
    msg_key   BLOB    NOT NULL,
    msg_value BLOB,
    headers   BLOB,
    ts        INTEGER NOT NULL,
    PRIMARY KEY (topic, part, seq)
);

-- 消费组提交的位置：next_seq 是下次从哪个序号开始读，即已处理的最后一条的序号加 1。
CREATE TABLE mqueue_offsets (
    group_id   TEXT    NOT NULL,
    topic      TEXT    NOT NULL,
    part       INTEGER NOT NULL,
    next_seq   INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

-- 消费组成员：每个运行中的消费者实例一行，按心跳续期，过期的成员由其他成员删除。topics 是订阅的 topic，逗号分隔。
CREATE TABLE mqueue_members (
    group_id   TEXT    NOT NULL,
    member_id  TEXT    NOT NULL,
    client     TEXT    NOT NULL,
    topics     TEXT    NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (group_id, member_id)
);

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，按心跳续期，过期后其他成员可以抢占。
CREATE TABLE mqueue_claims (
    group_id   TEXT    NOT NULL,
    topic      TEXT    NOT NULL,
    part       INTEGER NOT NULL,
    member_id  TEXT    NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);
