-- 发号表：一行一个号段，internal/infra/isequence 从这里领下一个编号。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 名字不加引号，Oracle 存成大写，mdb 的 Oracle 驱动生成的 SQL 也不加引号。
-- Oracle 把空字符串存成 NULL，可以为空的文字列（prefix、separator_char）允许 NULL，读的时候当成空字符串。
CREATE TABLE sequence (
    tenant_id      NUMBER(19)                  NOT NULL,           -- 租户 ID，对应 tenant.tenant_id；全平台共用的号段是 0
    name           VARCHAR2(64 CHAR)           NOT NULL,           -- 号段的名字：tenant_code 租户编号，account_code 账号编号
    prefix         VARCHAR2(16 CHAR)           DEFAULT '',         -- 前缀，如 GS，空字符串存成 NULL
    separator_char VARCHAR2(1 CHAR)            DEFAULT '',         -- 放在前缀和序号之间的字符，空字符串存成 NULL
    current_value  NUMBER(19)                  DEFAULT 0 NOT NULL, -- 已经发到几，下一个号是它加一
    pad_width      NUMBER(5)                   DEFAULT 6 NOT NULL, -- 序号前面补 0 补到几位，超过就照实写
    created_at     TIMESTAMP(6) WITH TIME ZONE NOT NULL,           -- 创建时间（UTC），精确到微秒
    updated_at     TIMESTAMP(6) WITH TIME ZONE NOT NULL,           -- 最后修改时间（UTC），精确到微秒
    PRIMARY KEY (tenant_id, name)
);

-- 租户编号的号段，全平台共用，发出的第一个号是 GS000001。
-- 时区写偏移量 +00:00，不写名字 UTC：存了名字，客户端和服务器的时区文件版本不同时读不出来（ORA-01805）
INSERT INTO sequence (tenant_id, name, prefix, separator_char, current_value, pad_width, created_at, updated_at)
VALUES (0, 'tenant_code', 'GS', '', 0, 6, SYSTIMESTAMP AT TIME ZONE '+00:00', SYSTIMESTAMP AT TIME ZONE '+00:00');
