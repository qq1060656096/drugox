-- mqueue database 驱动在 MySQL 上的表，由 Schema("mysql") 返回。放进项目迁移目录里队列所在分组（连接参数的 database_group）的
-- 一个迁移文件，模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- 需要 MySQL 8.0 及以上，表用 InnoDB；sql_mode 要是严格模式（STRICT_TRANS_TABLES），第一次用到时检查。
-- 时间列：ts 是 Unix 纳秒，expires_at 是 Unix 毫秒（数据库的时钟）。
-- topic 名、消费组 ID 只有字母、数字、'.'、'_'、'-'，用 ascii_bin：按字节比较，和 Kafka 一样区分大小写。
-- key、内容、header 各不超过 16 MiB（MEDIUMBLOB），超过时发送报错。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入；topic 有几行就有几个分区。
-- next_offset 是下一条写入这个分区的记录的 offset，发送时在事务里加上条数。
CREATE TABLE mqueue_partitions (
    topic       VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'topic 名',
    part        INT    NOT NULL COMMENT '分区号，从 0 开始',
    next_offset BIGINT NOT NULL COMMENT '下一条写入这个分区的记录的 offset',
    PRIMARY KEY (topic, part)
) ENGINE = InnoDB;

-- 记录：msg_offset 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic      VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'topic 名',
    part       INT        NOT NULL COMMENT '分区号，从 0 开始',
    msg_offset BIGINT     NOT NULL COMMENT '记录在分区里的 offset，从 0 开始',
    msg_key    MEDIUMBLOB NOT NULL COMMENT '消息的 key，空表示没有 key',
    msg_value  MEDIUMBLOB COMMENT '消息内容，NULL 表示没有内容',
    headers    MEDIUMBLOB COMMENT '按 JSON 编码的 header 列表，NULL 表示没有 header',
    ts         BIGINT     NOT NULL COMMENT '写入时间，Unix 纳秒',
    PRIMARY KEY (topic, part, msg_offset)
) ENGINE = InnoDB;

-- 消费组提交的位置：next_offset 是下次从哪个 offset 开始读，即处理完的最后一条的 offset 加 1，和 Kafka 提交的 offset 一样。
-- 死信消费组在死信 topic 上提交的位置就是死信的游标。
CREATE TABLE mqueue_offsets (
    group_id    VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '消费组 ID',
    topic       VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'topic 名',
    part        INT    NOT NULL COMMENT '分区号，从 0 开始',
    next_offset BIGINT NOT NULL COMMENT '下次从这个 offset 开始读',
    PRIMARY KEY (group_id, topic, part)
) ENGINE = InnoDB;

-- 消费组成员：每个运行中的消费者一行，每隔 session_timeout 的三分之一续期，过期的成员由别的成员删除。
-- topics 是订阅的 topic，空格分隔；client 是主机名和进程号。
CREATE TABLE mqueue_members (
    group_id   VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '消费组 ID',
    member_id  VARCHAR(64)  CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '成员 ID，随机生成',
    client     TEXT   NOT NULL COMMENT '成员所在的主机名和进程号',
    topics     TEXT   CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '订阅的 topic，空格分隔',
    expires_at BIGINT NOT NULL COMMENT '过期时间，Unix 毫秒',
    PRIMARY KEY (group_id, member_id)
) ENGINE = InnoDB;

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，随成员续期，过期后别的成员可以拿走。
-- 按成员续期、释放时走 member 索引，只锁这个成员的行。
CREATE TABLE mqueue_claims (
    group_id   VARCHAR(128) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '消费组 ID',
    topic      VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'topic 名',
    part       INT    NOT NULL COMMENT '分区号，从 0 开始',
    member_id  VARCHAR(64)  CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '持有锁的成员 ID',
    expires_at BIGINT NOT NULL COMMENT '过期时间，Unix 毫秒',
    PRIMARY KEY (group_id, topic, part),
    KEY member (group_id, member_id)
) ENGINE = InnoDB;
