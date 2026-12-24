-- 发号表：一行一个号段，internal/infra/isequence 从这里领下一个编号。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE sequence (
    tenant_id      INTEGER  NOT NULL,            -- 租户 ID，对应 tenant.tenant_id；全平台共用的号段是 0
    name           TEXT     NOT NULL,            -- 号段的名字，最长 64 个字符：tenant_code 租户编号，account_code 账号编号
    prefix         TEXT     NOT NULL DEFAULT '', -- 前缀，如 GS，最长 16 个字符
    separator_char TEXT     NOT NULL DEFAULT '', -- 放在前缀和序号之间的字符，最多 1 个
    current_value  INTEGER  NOT NULL DEFAULT 0,  -- 已经发到几，下一个号是它加一
    pad_width      INTEGER  NOT NULL DEFAULT 6,  -- 序号前面补 0 补到几位，超过就照实写
    created_at     DATETIME NOT NULL,            -- 创建时间（UTC）
    updated_at     DATETIME NOT NULL,            -- 最后修改时间（UTC）
    PRIMARY KEY (tenant_id, name)
);

-- 租户编号的号段，全平台共用，发出的第一个号是 GS000001。
-- 时间写成 2026-12-24 00:00:00.000+00:00 这种带时区的格式，和 Go 的驱动写进去的一样，读得回来
INSERT INTO sequence (tenant_id, name, prefix, separator_char, current_value, pad_width, created_at, updated_at)
VALUES (0, 'tenant_code', 'GS', '', 0, 6, strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'), strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'));
