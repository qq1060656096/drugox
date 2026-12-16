-- 模块 product 的表。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE products (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '记录 ID',
    -- drugox:if tenant_rows
    tenant_id   VARCHAR(64)     NOT NULL COMMENT '租户 ID，读写时按它过滤',
    -- drugox:end
    name        VARCHAR(100)    NOT NULL COMMENT '名称',
    description VARCHAR(2000)   NOT NULL DEFAULT '' COMMENT '描述',
    status      VARCHAR(16)     NOT NULL DEFAULT 'active' COMMENT '状态：active 启用，inactive 停用',
    created_at  DATETIME(3)     NOT NULL COMMENT '创建时间，精确到毫秒',
    updated_at  DATETIME(3)     NOT NULL COMMENT '最后修改时间，精确到毫秒',
    PRIMARY KEY (id),
    -- drugox:if tenant_rows
    KEY idx_products_tenant (tenant_id, id),
    -- drugox:end
    KEY idx_products_status (status)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
