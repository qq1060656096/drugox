-- 模块 product 的表。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
CREATE TABLE products (
    id          BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 记录 ID
    -- drugox:if tenant_rows
    tenant_id   NVARCHAR(64)      NOT NULL,                   -- 租户 ID，读写时按它过滤
    -- drugox:end
    name        NVARCHAR(100)     NOT NULL,                   -- 名称
    description NVARCHAR(2000)    NOT NULL DEFAULT N'',       -- 描述
    status      NVARCHAR(16)      NOT NULL DEFAULT N'active', -- 状态：active 启用，inactive 停用
    created_at  DATETIMEOFFSET(3) NOT NULL,                   -- 创建时间，精确到毫秒
    updated_at  DATETIMEOFFSET(3) NOT NULL                    -- 最后修改时间，精确到毫秒
);

CREATE INDEX idx_products_status ON products (status);
-- drugox:if tenant_rows
CREATE INDEX idx_products_tenant ON products (tenant_id, id);
-- drugox:end
