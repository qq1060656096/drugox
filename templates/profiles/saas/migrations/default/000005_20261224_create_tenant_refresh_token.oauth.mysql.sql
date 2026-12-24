-- 模块 oauth 的表：refresh token，一张一行。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE tenant_refresh_token (
    refresh_token_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'refresh token ID',
    token_hash       CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'token 的 SHA-256，十六进制小写；不存原文',
    tenant_id        BIGINT UNSIGNED NOT NULL COMMENT '租户 ID，对应 tenant.tenant_id',
    account_id       BIGINT UNSIGNED NOT NULL COMMENT '账号 ID，对应 tenant_account.account_id',
    chain_id         CHAR(26) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT 'ULID；每次登录开一条链，续期都在这条链上',
    expires_at       DATETIME(6)     NOT NULL COMMENT '过期时间（UTC），发出后 30 天',
    used_at          DATETIME(6)     NULL COMMENT '第一次续期用掉的时间（UTC），没用时为 NULL',
    reuse_count      INT UNSIGNED    NOT NULL DEFAULT 0 COMMENT '第一次用掉后，宽限期（10 秒）内又拿来续期几次；改它也是为了占住这一行',
    revoked_at       DATETIME(6)     NULL COMMENT '作废的时间（UTC），没作废时为 NULL',
    created_at       DATETIME(6)     NOT NULL COMMENT '发出时间（UTC），精确到微秒',
    PRIMARY KEY (refresh_token_id),
    UNIQUE KEY uk_token_hash (token_hash),
    KEY idx_account (account_id),
    -- 整条链一起作废
    KEY idx_chain (chain_id),
    -- 清理过期的
    KEY idx_expires_at (expires_at)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
