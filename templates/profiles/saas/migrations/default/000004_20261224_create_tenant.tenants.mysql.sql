-- 模块 tenants 的表：租户、业务库的登记。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE tenant (
    tenant_id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '租户 ID',
    tenant_code        VARCHAR(32)     NOT NULL COMMENT '租户编号，对外用，存大写',
    name               VARCHAR(64)     NOT NULL COMMENT '租户名',
    registrant_contact VARCHAR(128)    NULL COMMENT '注册人的手机号，一个号只能注册一家；不是自己注册的为 NULL',
    status             TINYINT         NOT NULL DEFAULT 1 COMMENT '1 启用，2 停用',
    expires_at         DATETIME(6)     NULL COMMENT '到期时间（UTC），NULL 表示不到期',
    db_name            VARCHAR(64)     NULL COMMENT '分到的业务库，对应 business_database.name，没分时为 NULL',
    is_test            TINYINT         NOT NULL DEFAULT 0 COMMENT '1 是测试租户',
    time_zone          VARCHAR(64)     NOT NULL COMMENT '时区，如 Asia/Shanghai',
    created_at         DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at         DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (tenant_id),
    UNIQUE KEY uk_tenant_code (tenant_code),
    -- registrant_contact 可以为空：唯一键里 NULL 不算重复，为空的租户可以有很多个
    UNIQUE KEY uk_registrant_contact (registrant_contact),
    KEY idx_db_name (db_name)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE business_database (
    business_database_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '业务库 ID',
    name                 VARCHAR(64)     NOT NULL COMMENT '业务库名，跨主机唯一',
    host                 VARCHAR(253)    NULL COMMENT '业务库主机名或 IP 地址',
    port                 INT UNSIGNED    NULL COMMENT '业务库 TCP 端口',
    accept_new_tenant    TINYINT         NOT NULL DEFAULT 0 COMMENT '1 收新租户，注册时从收的里面随机挑一个；0 不收',
    created_at           DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at           DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (business_database_id),
    UNIQUE KEY uk_name (name)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
