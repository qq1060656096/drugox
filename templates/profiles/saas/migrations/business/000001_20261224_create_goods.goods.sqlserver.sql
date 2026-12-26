-- 模块 goods 的表：商品，每个业务库里各有一张。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE goods (
    goods_id   BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 商品 ID
    tenant_id  BIGINT            NOT NULL,           -- 租户 ID，对应公共库的 tenant.tenant_id；同一个库里有好几家，读写都要带上它
    name       NVARCHAR(256)     NOT NULL,           -- 商品名
    price      BIGINT            NOT NULL DEFAULT 0, -- 单价，单位是分
    status     SMALLINT          NOT NULL DEFAULT 1, -- 1 上架，2 下架
    created_at DATETIMEOFFSET(6) NOT NULL,           -- 创建时间（UTC），精确到微秒
    updated_at DATETIMEOFFSET(6) NOT NULL            -- 最后修改时间（UTC），精确到微秒
);

-- 列出一家的商品
CREATE INDEX idx_goods_tenant ON goods (tenant_id, goods_id);
