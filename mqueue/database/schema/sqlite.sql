-- mqueue database 驱动在 SQLite 上的表，由 Schema("sqlite") 返回。放进项目迁移目录里队列所在分组的一个迁移文件，
-- 模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- 时间列：ts 是 Unix 纳秒，expires_at、updated_at 是 Unix 毫秒。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入。next_seq 是下一条记录的序号，发送时在事务里加上。
CREATE TABLE mqueue_partitions (
    topic    TEXT    NOT NULL, -- 主题名称
    part     INTEGER NOT NULL, -- 主题内的分区编号，从 0 开始
    next_seq INTEGER NOT NULL, -- 下一条写入该分区的消息序号
    PRIMARY KEY (topic, part)
);

-- 记录：seq 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic     TEXT    NOT NULL, -- 主题名称
    part      INTEGER NOT NULL, -- 主题内的分区编号，从 0 开始
    seq       INTEGER NOT NULL, -- 消息在分区内的序号，从 0 开始
    msg_key   BLOB    NOT NULL, -- 消息键，用于选择分区
    msg_value BLOB,             -- 消息正文，NULL 表示无内容
    headers   BLOB,             -- 按 JSON 编码的消息头列表
    ts        INTEGER NOT NULL, -- 消息时间戳，单位为 Unix 纳秒
    PRIMARY KEY (topic, part, seq)
);

-- 消费组提交的位置：next_seq 是下次从哪个序号开始读，即已处理的最后一条的序号加 1。
CREATE TABLE mqueue_offsets (
    group_id   TEXT    NOT NULL, -- 消费组标识
    topic      TEXT    NOT NULL, -- 主题名称
    part       INTEGER NOT NULL, -- 主题内的分区编号，从 0 开始
    next_seq   INTEGER NOT NULL, -- 消费组下次从该分区读取的消息序号
    updated_at INTEGER NOT NULL, -- 消费位置最后提交时间，单位为 Unix 毫秒
    PRIMARY KEY (group_id, topic, part)
);

-- 消费组成员：每个运行中的消费者实例一行，按心跳续期，过期的成员由其他成员删除。topics 是订阅的 topic，逗号分隔。
-- client 是主机名和进程号。
CREATE TABLE mqueue_members (
    group_id   TEXT    NOT NULL, -- 消费组标识
    member_id  TEXT    NOT NULL, -- 消费者实例标识
    client     TEXT    NOT NULL, -- 消费者所在的主机名和进程号
    topics     TEXT    NOT NULL, -- 订阅的主题名称列表，以逗号分隔
    expires_at INTEGER NOT NULL, -- 成员心跳过期时间，单位为 Unix 毫秒
    PRIMARY KEY (group_id, member_id)
);

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，按心跳续期，过期后其他成员可以抢占。
CREATE TABLE mqueue_claims (
    group_id   TEXT    NOT NULL, -- 消费组标识
    topic      TEXT    NOT NULL, -- 主题名称
    part       INTEGER NOT NULL, -- 主题内的分区编号，从 0 开始
    member_id  TEXT    NOT NULL, -- 持有分区锁的消费者实例标识
    expires_at INTEGER NOT NULL, -- 分区锁过期时间，单位为 Unix 毫秒
    PRIMARY KEY (group_id, topic, part)
);
