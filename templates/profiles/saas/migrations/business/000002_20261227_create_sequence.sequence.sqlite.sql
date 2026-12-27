-- 业务库的发号表和用号的记录在同一个事务里写入。每家租户的业务号段由使用它的模块定义。
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE sequence (
    tenant_id      INTEGER  NOT NULL,            -- 当前租户 ID
    name           TEXT     NOT NULL,            -- 号段的名字，最长 64 个字符：如 order_code
    prefix         TEXT     NOT NULL DEFAULT '', -- 前缀，如 GS，最长 16 个字符
    separator_char TEXT     NOT NULL DEFAULT '', -- 放在前缀和序号之间的字符，最多 1 个
    current_value  INTEGER  NOT NULL DEFAULT 0,  -- 已经发到几，下一个号是它加一
    pad_width      INTEGER  NOT NULL DEFAULT 6,  -- 序号前面补 0 补到几位，超过就照实写
    created_at     DATETIME NOT NULL,            -- 创建时间（UTC）
    updated_at     DATETIME NOT NULL,            -- 最后修改时间（UTC）
    PRIMARY KEY (tenant_id, name)
);
