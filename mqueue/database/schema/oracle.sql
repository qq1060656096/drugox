-- mqueue database 驱动在 Oracle 上的表，由 Schema("oracle") 返回。放进项目迁移目录里队列所在分组的一个迁移文件，
-- 模块写 mqueue，用 migrate up 执行；已经执行过的迁移不要再改，表结构变了时新增一个迁移。
-- 需要 Oracle 12.2 及以上，表建在连接的当前 schema 里（CURRENT_SCHEMA，即 mdb 的库名）。
-- 表名、列名不加引号，Oracle 存成大写；驱动的 SQL 也不加引号，按大写匹配。
-- 时间列：ts 是 Unix 纳秒，expires_at、updated_at 是 Unix 毫秒（数据库的时钟）。
-- 名字列是 VARCHAR2，会话的 NLS_COMP 是默认的 BINARY 时按字节比较，和 SQLite 一样区分大小写。
-- key、内容、header 是 BLOB。Oracle 把长度为 0 的值存成 NULL，所以 msg_key 允许 NULL（读出来是空的 key），
-- 内容为空的消息读出来是没有内容（nil）。

-- 分区：每个 topic 的每个分区一行，由 queue topic create 插入。next_seq 是下一条记录的序号，发送时在事务里加上。
CREATE TABLE mqueue_partitions (
    topic    VARCHAR2(255) NOT NULL,
    part     NUMBER(10)    NOT NULL,
    next_seq NUMBER(19)    NOT NULL,
    PRIMARY KEY (topic, part)
);

-- 记录：seq 在分区里从 0 开始连续编号，按保留时间从前往后删除。msg_value 为 NULL 表示没有内容，headers 是 JSON。
CREATE TABLE mqueue_records (
    topic     VARCHAR2(255) NOT NULL,
    part      NUMBER(10)    NOT NULL,
    seq       NUMBER(19)    NOT NULL,
    msg_key   BLOB,
    msg_value BLOB,
    headers   BLOB,
    ts        NUMBER(19)    NOT NULL,
    PRIMARY KEY (topic, part, seq)
);

-- 消费组提交的位置：next_seq 是下次从哪个序号开始读，即已处理的最后一条的序号加 1。
CREATE TABLE mqueue_offsets (
    group_id   VARCHAR2(255) NOT NULL,
    topic      VARCHAR2(255) NOT NULL,
    part       NUMBER(10)    NOT NULL,
    next_seq   NUMBER(19)    NOT NULL,
    updated_at NUMBER(19)    NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

-- 消费组成员：每个运行中的消费者实例一行，按心跳续期，过期的成员由其他成员删除。topics 是订阅的 topic，逗号分隔。
-- client 是主机名和进程号。
CREATE TABLE mqueue_members (
    group_id   VARCHAR2(255) NOT NULL,
    member_id  VARCHAR2(64)  NOT NULL,
    client     CLOB          NOT NULL,
    topics     CLOB          NOT NULL,
    expires_at NUMBER(19)    NOT NULL,
    PRIMARY KEY (group_id, member_id)
);

-- 分区锁：一个消费组的一个分区同一时间只能被一个成员持有，按心跳续期，过期后其他成员可以抢占。
-- 按成员续期、释放时走 mqueue_claims_member 索引。
CREATE TABLE mqueue_claims (
    group_id   VARCHAR2(255) NOT NULL,
    topic      VARCHAR2(255) NOT NULL,
    part       NUMBER(10)    NOT NULL,
    member_id  VARCHAR2(64)  NOT NULL,
    expires_at NUMBER(19)    NOT NULL,
    PRIMARY KEY (group_id, topic, part)
);

CREATE INDEX mqueue_claims_member ON mqueue_claims (group_id, member_id);
