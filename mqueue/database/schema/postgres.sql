-- mqueue database 驱动在 PostgreSQL 上的表，由 Schema("postgres") 返回。放进项目迁移目录里队列所在分组（连接参数的 database_group）的
-- 一个迁移文件，模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- 表建在连接的 search_path 里的第一个 schema（mdb 的库名）里。synchronous_commit 不可以是 off，第一次用到时检查。
-- 时间列：ts 是 Unix 纳秒，expires_at 是 Unix 毫秒（数据库的时钟）。
-- topic 名、消费组 ID 只有字母、数字、'.'、'_'、'-'，用 COLLATE "C"：按字节比较，和 Kafka 一样区分大小写。
-- key、内容、header 是 BYTEA，各不超过 1 GiB。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入；topic 有几行就有几个分区。
-- next_offset 是下一条写入这个分区的记录的 offset，发送时在事务里加上条数。
CREATE TABLE mqueue_partitions (
    topic       VARCHAR(255) COLLATE "C" NOT NULL,
    part        INTEGER NOT NULL,
    next_offset BIGINT  NOT NULL,
    PRIMARY KEY (topic, part)
);

COMMENT ON TABLE mqueue_partitions IS '分区：每个 topic 的每个分区一行';
COMMENT ON COLUMN mqueue_partitions.topic IS 'topic 名';
COMMENT ON COLUMN mqueue_partitions.part IS '分区号，从 0 开始';
COMMENT ON COLUMN mqueue_partitions.next_offset IS '下一条写入这个分区的记录的 offset';

-- 记录：msg_offset 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic      VARCHAR(255) COLLATE "C" NOT NULL,
    part       INTEGER NOT NULL,
    msg_offset BIGINT  NOT NULL,
    msg_key    BYTEA   NOT NULL,
    msg_value  BYTEA,
    headers    BYTEA,
    ts         BIGINT  NOT NULL,
    PRIMARY KEY (topic, part, msg_offset)
);

COMMENT ON TABLE mqueue_records IS '记录：按保留时间从前往后删除';
COMMENT ON COLUMN mqueue_records.topic IS 'topic 名';
COMMENT ON COLUMN mqueue_records.part IS '分区号，从 0 开始';
COMMENT ON COLUMN mqueue_records.msg_offset IS '记录在分区里的 offset，从 0 开始';
COMMENT ON COLUMN mqueue_records.msg_key IS '消息的 key，空表示没有 key';
COMMENT ON COLUMN mqueue_records.msg_value IS '消息内容，NULL 表示没有内容';
COMMENT ON COLUMN mqueue_records.headers IS '按 JSON 编码的 header 列表，NULL 表示没有 header';
COMMENT ON COLUMN mqueue_records.ts IS '写入时间，Unix 纳秒';

-- 消费组提交的位置：next_offset 是下次从哪个 offset 开始读，即处理完的最后一条的 offset 加 1，和 Kafka 提交的 offset 一样。
-- 死信消费组在死信 topic 上提交的位置就是死信的游标。
CREATE TABLE mqueue_offsets (
    group_id    VARCHAR(128) COLLATE "C" NOT NULL,
    topic       VARCHAR(255) COLLATE "C" NOT NULL,
    part        INTEGER NOT NULL,
    next_offset BIGINT  NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

COMMENT ON TABLE mqueue_offsets IS '消费组提交的位置';
COMMENT ON COLUMN mqueue_offsets.group_id IS '消费组 ID';
COMMENT ON COLUMN mqueue_offsets.topic IS 'topic 名';
COMMENT ON COLUMN mqueue_offsets.part IS '分区号，从 0 开始';
COMMENT ON COLUMN mqueue_offsets.next_offset IS '下次从这个 offset 开始读';

-- 消费组成员：每个运行中的消费者一行，每隔 session_timeout 的三分之一续期，过期的成员由别的成员删除。
-- topics 是订阅的 topic，空格分隔；client 是主机名和进程号。
CREATE TABLE mqueue_members (
    group_id   VARCHAR(128) COLLATE "C" NOT NULL,
    member_id  VARCHAR(64)  COLLATE "C" NOT NULL,
    client     TEXT   NOT NULL,
    topics     TEXT   COLLATE "C" NOT NULL,
    expires_at BIGINT NOT NULL,
    PRIMARY KEY (group_id, member_id)
);

COMMENT ON TABLE mqueue_members IS '消费组成员：每个运行中的消费者一行';
COMMENT ON COLUMN mqueue_members.group_id IS '消费组 ID';
COMMENT ON COLUMN mqueue_members.member_id IS '成员 ID，随机生成';
COMMENT ON COLUMN mqueue_members.client IS '成员所在的主机名和进程号';
COMMENT ON COLUMN mqueue_members.topics IS '订阅的 topic，空格分隔';
COMMENT ON COLUMN mqueue_members.expires_at IS '过期时间，Unix 毫秒';

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，随成员续期，过期后别的成员可以拿走。
-- 按成员续期、释放时走 mqueue_claims_member 索引。
CREATE TABLE mqueue_claims (
    group_id   VARCHAR(128) COLLATE "C" NOT NULL,
    topic      VARCHAR(255) COLLATE "C" NOT NULL,
    part       INTEGER NOT NULL,
    member_id  VARCHAR(64)  COLLATE "C" NOT NULL,
    expires_at BIGINT  NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

CREATE INDEX mqueue_claims_member ON mqueue_claims (group_id, member_id);

COMMENT ON TABLE mqueue_claims IS '分区锁：一个消费组的一个分区同一时间只能被一个成员持有';
COMMENT ON COLUMN mqueue_claims.group_id IS '消费组 ID';
COMMENT ON COLUMN mqueue_claims.topic IS 'topic 名';
COMMENT ON COLUMN mqueue_claims.part IS '分区号，从 0 开始';
COMMENT ON COLUMN mqueue_claims.member_id IS '持有锁的成员 ID';
COMMENT ON COLUMN mqueue_claims.expires_at IS '过期时间，Unix 毫秒';
