-- 业务库的发号表和用号的记录在同一个事务里写入。每家租户的业务号段由使用它的模块定义。
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE sequence (
    tenant_id      BIGINT         NOT NULL,            -- 当前租户 ID
    name           VARCHAR(64)    NOT NULL,            -- 号段的名字：如 order_code
    prefix         VARCHAR(16)    NOT NULL DEFAULT '', -- 前缀，如 GS
    separator_char VARCHAR(1)     NOT NULL DEFAULT '', -- 放在前缀和序号之间的字符
    current_value  BIGINT         NOT NULL DEFAULT 0,  -- 已经发到几，下一个号是它加一
    pad_width      SMALLINT       NOT NULL DEFAULT 6,  -- 序号前面补 0 补到几位，超过就照实写
    created_at     TIMESTAMPTZ(6) NOT NULL,            -- 创建时间，精确到微秒
    updated_at     TIMESTAMPTZ(6) NOT NULL,            -- 最后修改时间，精确到微秒
    PRIMARY KEY (tenant_id, name)
);
