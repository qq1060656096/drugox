-- 模块 oauth 的表：refresh token，一张一行。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
CREATE TABLE tenant_refresh_token (
    refresh_token_id BIGINT            IDENTITY(1,1) PRIMARY KEY, -- refresh token ID
    token_hash       NVARCHAR(64)      NOT NULL,           -- token 的 SHA-256，十六进制小写；不存原文
    tenant_id        BIGINT            NOT NULL,           -- 租户 ID，对应 tenant.tenant_id
    account_id       BIGINT            NOT NULL,           -- 账号 ID，对应 tenant_account.account_id
    chain_id         NVARCHAR(26)      NOT NULL,           -- ULID；每次登录开一条链，续期都在这条链上
    expires_at       DATETIMEOFFSET(6) NOT NULL,           -- 过期时间（UTC），发出后 30 天
    used_at          DATETIMEOFFSET(6) NULL,               -- 第一次续期用掉的时间（UTC），没用时为 NULL
    reuse_count      INT               NOT NULL DEFAULT 0, -- 第一次用掉后，宽限期（10 秒）内又拿来续期几次；改它也是为了占住这一行
    revoked_at       DATETIMEOFFSET(6) NULL,               -- 作废的时间（UTC），没作废时为 NULL
    created_at       DATETIMEOFFSET(6) NOT NULL            -- 发出时间（UTC），精确到微秒
);

CREATE UNIQUE INDEX uk_token_hash ON tenant_refresh_token (token_hash);
CREATE INDEX idx_account ON tenant_refresh_token (account_id);
-- 整条链一起作废
CREATE INDEX idx_chain ON tenant_refresh_token (chain_id);
-- 清理过期的
CREATE INDEX idx_expires_at ON tenant_refresh_token (expires_at);
