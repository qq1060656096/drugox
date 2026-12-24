-- mqueue database 驱动在 SQLite 上的表，由 Schema("sqlite") 返回。放进项目迁移目录里队列所在分组（连接参数的 database_group）的
-- 一个迁移文件，模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- DSN 要带 _journal_mode=WAL、_busy_timeout（如 5000）和 _synchronous=FULL，打开连接时检查。
-- 时间列：ts 是 Unix 纳秒，expires_at 是 Unix 毫秒。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入；topic 有几行就有几个分区。
-- next_offset 是下一条写入这个分区的记录的 offset，发送时在事务里加上条数。
CREATE TABLE mqueue_partitions (
    topic       TEXT    NOT NULL, -- topic 名
    part        INTEGER NOT NULL, -- 分区号，从 0 开始
    next_offset INTEGER NOT NULL, -- 下一条写入这个分区的记录的 offset
    PRIMARY KEY (topic, part)
);

-- 记录：msg_offset 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic      TEXT    NOT NULL, -- topic 名
    part       INTEGER NOT NULL, -- 分区号，从 0 开始
    msg_offset INTEGER NOT NULL, -- 记录在分区里的 offset，从 0 开始
    msg_key    BLOB    NOT NULL, -- 消息的 key，空表示没有 key
    msg_value  BLOB,             -- 消息内容，NULL 表示没有内容
    headers    BLOB,             -- 按 JSON 编码的 header 列表，NULL 表示没有 header
    ts         INTEGER NOT NULL, -- 写入时间，Unix 纳秒
    PRIMARY KEY (topic, part, msg_offset)
);

-- 消费组提交的位置：next_offset 是下次从哪个 offset 开始读，即处理完的最后一条的 offset 加 1，和 Kafka 提交的 offset 一样。
-- 死信消费组在死信 topic 上提交的位置就是死信的游标。
CREATE TABLE mqueue_offsets (
    group_id    TEXT    NOT NULL, -- 消费组 ID
    topic       TEXT    NOT NULL, -- topic 名
    part        INTEGER NOT NULL, -- 分区号，从 0 开始
    next_offset INTEGER NOT NULL, -- 下次从这个 offset 开始读
    PRIMARY KEY (group_id, topic, part)
);

-- 消费组成员：每个运行中的消费者一行，每隔 session_timeout 的三分之一续期，过期的成员由别的成员删除。
-- topics 是订阅的 topic，空格分隔；client 是主机名和进程号。
CREATE TABLE mqueue_members (
    group_id   TEXT    NOT NULL, -- 消费组 ID
    member_id  TEXT    NOT NULL, -- 成员 ID，随机生成
    client     TEXT    NOT NULL, -- 成员所在的主机名和进程号
    topics     TEXT    NOT NULL, -- 订阅的 topic，空格分隔
    expires_at INTEGER NOT NULL, -- 过期时间，Unix 毫秒
    PRIMARY KEY (group_id, member_id)
);

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，随成员续期，过期后别的成员可以拿走。
CREATE TABLE mqueue_claims (
    group_id   TEXT    NOT NULL, -- 消费组 ID
    topic      TEXT    NOT NULL, -- topic 名
    part       INTEGER NOT NULL, -- 分区号，从 0 开始
    member_id  TEXT    NOT NULL, -- 持有锁的成员 ID
    expires_at INTEGER NOT NULL, -- 过期时间，Unix 毫秒
    PRIMARY KEY (group_id, topic, part)
);

CREATE INDEX mqueue_claims_member ON mqueue_claims (group_id, member_id);
