-- 模块 goods 的表：商品，每个业务库里各有一张。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE goods (
    goods_id   BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '商品 ID',
    tenant_id  BIGINT UNSIGNED NOT NULL COMMENT '租户 ID，对应公共库的 tenant.tenant_id；同一个库里有好几家，读写都要带上它',
    name       VARCHAR(128)    NOT NULL COMMENT '商品名',
    price      BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '单价，单位是分',
    status     TINYINT         NOT NULL DEFAULT 1 COMMENT '1 上架，2 下架',
    created_at DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (goods_id),
    -- 列出一家的商品
    KEY idx_goods_tenant (tenant_id, goods_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
