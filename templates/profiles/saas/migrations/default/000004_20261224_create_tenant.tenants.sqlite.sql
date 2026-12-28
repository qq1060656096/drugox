-- 模块 tenants 的表：租户、业务库的登记。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE tenant (
    tenant_id          INTEGER PRIMARY KEY AUTOINCREMENT, -- 租户 ID
    tenant_code        TEXT     NOT NULL,                 -- 租户编号，对外用，存大写，最长 32 个字符
    name               TEXT     NOT NULL,                 -- 租户名，最长 64 个字符
    registrant_contact TEXT,                              -- 注册人的手机号，一个号只能注册一家；不是自己注册的为 NULL
    status             INTEGER  NOT NULL DEFAULT 1,       -- 1 启用，2 停用
    expires_at         DATETIME,                          -- 到期时间（UTC），NULL 表示不到期
    db_name            TEXT,                              -- 分到的业务库，对应 business_database.name，没分时为 NULL
    is_test            INTEGER  NOT NULL DEFAULT 0,       -- 1 是测试租户
    time_zone          TEXT     NOT NULL,                 -- 时区，如 Asia/Shanghai
    created_at         DATETIME NOT NULL,                 -- 创建时间（UTC）
    updated_at         DATETIME NOT NULL                  -- 最后修改时间（UTC）
);

CREATE UNIQUE INDEX uk_tenant_code ON tenant (tenant_code);
-- registrant_contact 可以为空：唯一索引里 NULL 不算重复，为空的租户可以有很多个
CREATE UNIQUE INDEX uk_registrant_contact ON tenant (registrant_contact);
CREATE INDEX idx_db_name ON tenant (db_name);

CREATE TABLE business_database (
    business_database_id INTEGER PRIMARY KEY AUTOINCREMENT, -- 业务库 ID
    name                 TEXT     NOT NULL,                 -- 业务库名，跨主机唯一，最长 64 个字符
    host                 TEXT     NULL,                     -- 业务库主机名或 IP 地址
    port                 INTEGER  NULL,                     -- 业务库 TCP 端口
    accept_new_tenant    INTEGER  NOT NULL DEFAULT 0,       -- 1 收新租户，注册时从收的里面随机挑一个；0 不收
    created_at           DATETIME NOT NULL,                 -- 创建时间（UTC）
    updated_at           DATETIME NOT NULL                  -- 最后修改时间（UTC）
);

-- 索引名在一个库里不能重复，所以带上表名
CREATE UNIQUE INDEX uk_business_database_name ON business_database (name);
