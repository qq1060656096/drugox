-- 业务库的发号表和用号的记录在同一个事务里写入。每家租户的业务号段由使用它的模块定义。
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 名字不加引号，Oracle 存成大写，mdb 的 Oracle 驱动生成的 SQL 也不加引号。
-- Oracle 把空字符串存成 NULL，可以为空的文字列（prefix、separator_char）允许 NULL，读的时候当成空字符串。
CREATE TABLE sequence (
    tenant_id      NUMBER(19)                  NOT NULL,           -- 当前租户 ID
    name           VARCHAR2(64 CHAR)           NOT NULL,           -- 号段的名字：如 order_code
    prefix         VARCHAR2(16 CHAR)           DEFAULT '',         -- 前缀，如 GS，空字符串存成 NULL
    separator_char VARCHAR2(1 CHAR)            DEFAULT '',         -- 放在前缀和序号之间的字符，空字符串存成 NULL
    current_value  NUMBER(19)                  DEFAULT 0 NOT NULL, -- 已经发到几，下一个号是它加一
    pad_width      NUMBER(5)                   DEFAULT 6 NOT NULL, -- 序号前面补 0 补到几位，超过就照实写
    created_at     TIMESTAMP(6) WITH TIME ZONE NOT NULL,           -- 创建时间（UTC），精确到微秒
    updated_at     TIMESTAMP(6) WITH TIME ZONE NOT NULL,           -- 最后修改时间（UTC），精确到微秒
    PRIMARY KEY (tenant_id, name)
);
