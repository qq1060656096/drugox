-- 模块 goods 的表：商品，每个业务库里各有一张。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE goods (
    goods_id   INTEGER PRIMARY KEY AUTOINCREMENT, -- 商品 ID
    tenant_id  INTEGER  NOT NULL,                 -- 租户 ID，对应公共库的 tenant.tenant_id；同一个库里有好几家，读写都要带上它
    name       TEXT     NOT NULL,                 -- 商品名，最长 128 个字符
    price      INTEGER  NOT NULL DEFAULT 0,       -- 单价，单位是分
    status     INTEGER  NOT NULL DEFAULT 1,       -- 1 上架，2 下架
    created_at DATETIME NOT NULL,                 -- 创建时间（UTC）
    updated_at DATETIME NOT NULL                  -- 最后修改时间（UTC）
);

-- 列出一家的商品
CREATE INDEX idx_goods_tenant ON goods (tenant_id, goods_id);
