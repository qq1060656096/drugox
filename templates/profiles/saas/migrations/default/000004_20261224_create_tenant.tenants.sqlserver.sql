-- 模块 tenants 的表：租户、业务库的登记。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE tenant (
    tenant_id          BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 租户 ID
    tenant_code        NVARCHAR(32)      NOT NULL,           -- 租户编号，对外用，存大写
    name               NVARCHAR(128)     NOT NULL,           -- 租户名
    registrant_contact NVARCHAR(128)     NULL,               -- 注册人的手机号，一个号只能注册一家；不是自己注册的为 NULL
    status             SMALLINT          NOT NULL DEFAULT 1, -- 1 启用，2 停用
    expires_at         DATETIMEOFFSET(6) NULL,               -- 到期时间（UTC），NULL 表示不到期
    db_name            NVARCHAR(128)     NULL,               -- 分到的业务库，对应 business_database.name，没分时为 NULL
    is_test            SMALLINT          NOT NULL DEFAULT 0, -- 1 是测试租户
    time_zone          NVARCHAR(64)      NOT NULL,           -- 时区，如 Asia/Shanghai
    created_at         DATETIMEOFFSET(6) NOT NULL,           -- 创建时间（UTC），精确到微秒
    updated_at         DATETIMEOFFSET(6) NOT NULL            -- 最后修改时间（UTC），精确到微秒
);

CREATE UNIQUE INDEX uk_tenant_code ON tenant (tenant_code);
-- registrant_contact 可以为空：SQL Server 的唯一索引把 NULL 当成一样的值，只许有一行为空，
-- 所以加上条件，只有不为空的行才参加比较
CREATE UNIQUE INDEX uk_registrant_contact ON tenant (registrant_contact) WHERE registrant_contact IS NOT NULL;
CREATE INDEX idx_db_name ON tenant (db_name);

CREATE TABLE business_database (
    business_database_id BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 业务库 ID
    name                 NVARCHAR(128)     NOT NULL,           -- 业务库名，跨主机唯一
    host                 NVARCHAR(253)     NULL,               -- 业务库主机名或 IP 地址
    port                 INT               NULL,               -- 业务库 TCP 端口
    accept_new_tenant    SMALLINT          NOT NULL DEFAULT 0, -- 1 收新租户，注册时从收的里面随机挑一个；0 不收
    created_at           DATETIMEOFFSET(6) NOT NULL,           -- 创建时间（UTC），精确到微秒
    updated_at           DATETIMEOFFSET(6) NOT NULL            -- 最后修改时间（UTC），精确到微秒
);

CREATE UNIQUE INDEX uk_name ON business_database (name);
