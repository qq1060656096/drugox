-- 模块 verification 的表：发出去的验证码，每个号最近一次是什么时候发的。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE verification_code (
    verification_code_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '验证码 ID',
    contact_type         TINYINT         NOT NULL COMMENT '1 手机号，2 邮箱',
    contact              VARCHAR(128)    NOT NULL COMMENT '整理过的手机号或邮箱',
    purpose              TINYINT         NOT NULL COMMENT '用途：1 注册租户；2 找回密码、3 找回租户编号、4 登录、5 换号先不用',
    code_hash            CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '验证码的 SHA-256，十六进制小写；不存明文',
    fail_count           TINYINT         NOT NULL DEFAULT 0 COMMENT '试了几次没对上，到 5 次作废',
    expires_at           DATETIME(6)     NOT NULL COMMENT '过期时间（UTC），发出后 10 分钟',
    used_at              DATETIME(6)     NULL COMMENT '用掉的时间（UTC），没用时为 NULL',
    created_at           DATETIME(6)     NOT NULL COMMENT '发出时间（UTC），精确到微秒',
    PRIMARY KEY (verification_code_id),
    -- 找一个号最近发的验证码
    KEY idx_contact_purpose (contact, purpose, created_at),
    -- 清理过期的
    KEY idx_expires_at (expires_at)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

-- 一个号一行。同一个号 60 秒只能发一次：发之前先改这一行，几个请求同时来也只有一个改得到
CREATE TABLE verification_contact (
    verification_contact_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '号的 ID',
    contact                 VARCHAR(128)    NOT NULL COMMENT '整理过的手机号或邮箱',
    sent_at                 DATETIME(6)     NOT NULL COMMENT '最近一次给它发验证码的时间（UTC），不分用途',
    PRIMARY KEY (verification_contact_id),
    UNIQUE KEY uk_contact (contact)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
