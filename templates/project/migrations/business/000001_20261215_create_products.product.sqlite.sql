-- 模块 product 的表。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE products (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,  -- 记录 ID
    -- drugox:if tenant_rows
    tenant_id   TEXT     NOT NULL,                   -- 租户 ID，读写时按它过滤
    -- drugox:end
    name        TEXT     NOT NULL,                   -- 名称，最长 100 个字符（由 service 校验）
    description TEXT     NOT NULL DEFAULT '',        -- 描述，最长 2000 个字符
    status      TEXT     NOT NULL DEFAULT 'active',  -- 状态：active 启用，inactive 停用
    created_at  DATETIME NOT NULL,                   -- 创建时间（UTC），精确到毫秒
    updated_at  DATETIME NOT NULL                    -- 最后修改时间（UTC），精确到毫秒
);

CREATE INDEX idx_products_status ON products (status);
-- drugox:if tenant_rows
CREATE INDEX idx_products_tenant ON products (tenant_id, id);
-- drugox:end
