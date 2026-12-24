-- 发号表：一行一个号段，internal/infra/isequence 从这里领下一个编号。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
CREATE TABLE sequence (
    tenant_id      BIGINT            NOT NULL,             -- 租户 ID，对应 tenant.tenant_id；全平台共用的号段是 0
    name           NVARCHAR(64)      NOT NULL,             -- 号段的名字：tenant_code 租户编号，account_code 账号编号
    prefix         NVARCHAR(16)      NOT NULL DEFAULT N'', -- 前缀，如 GS
    separator_char NVARCHAR(1)       NOT NULL DEFAULT N'', -- 放在前缀和序号之间的字符
    current_value  BIGINT            NOT NULL DEFAULT 0,   -- 已经发到几，下一个号是它加一
    pad_width      SMALLINT          NOT NULL DEFAULT 6,   -- 序号前面补 0 补到几位，超过就照实写
    created_at     DATETIMEOFFSET(6) NOT NULL,             -- 创建时间（UTC），精确到微秒
    updated_at     DATETIMEOFFSET(6) NOT NULL,             -- 最后修改时间（UTC），精确到微秒
    PRIMARY KEY (tenant_id, name)
);

-- 租户编号的号段，全平台共用，发出的第一个号是 GS000001。SYSUTCDATETIME 存进 DATETIMEOFFSET 时偏移是 +00:00
INSERT INTO sequence (tenant_id, name, prefix, separator_char, current_value, pad_width, created_at, updated_at)
VALUES (0, N'tenant_code', N'GS', N'', 0, 6, SYSUTCDATETIME(), SYSUTCDATETIME());
