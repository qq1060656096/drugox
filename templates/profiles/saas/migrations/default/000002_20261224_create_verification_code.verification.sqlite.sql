-- 模块 verification 的表：发出去的验证码，每个号最近一次是什么时候发的。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE verification_code (
    verification_code_id INTEGER PRIMARY KEY AUTOINCREMENT, -- 验证码 ID
    contact_type         INTEGER  NOT NULL,                 -- 1 手机号，2 邮箱
    contact              TEXT     NOT NULL,                 -- 整理过的手机号或邮箱，最长 128 个字符
    purpose              INTEGER  NOT NULL,                 -- 用途：1 注册租户；2 找回密码、3 找回租户编号、4 登录、5 换号先不用
    code_hash            TEXT     NOT NULL,                 -- 验证码的 SHA-256，十六进制小写，64 个字符；不存明文
    fail_count           INTEGER  NOT NULL DEFAULT 0,       -- 试了几次没对上，到 5 次作废
    expires_at           DATETIME NOT NULL,                 -- 过期时间（UTC），发出后 10 分钟
    used_at              DATETIME,                          -- 用掉的时间（UTC），没用时为 NULL
    created_at           DATETIME NOT NULL                  -- 发出时间（UTC）
);

-- 找一个号最近发的验证码。索引名在一个库里不能重复，所以带上表名
CREATE INDEX idx_verification_code_contact_purpose ON verification_code (contact, purpose, created_at);
-- 清理过期的
CREATE INDEX idx_verification_code_expires_at ON verification_code (expires_at);

-- 一个号一行。同一个号 60 秒只能发一次：发之前先改这一行，几个请求同时来也只有一个改得到
CREATE TABLE verification_contact (
    verification_contact_id INTEGER PRIMARY KEY AUTOINCREMENT, -- 号的 ID
    contact                 TEXT     NOT NULL,                 -- 整理过的手机号或邮箱，最长 128 个字符
    sent_at                 DATETIME NOT NULL                  -- 最近一次给它发验证码的时间（UTC），不分用途
);

CREATE UNIQUE INDEX uk_verification_contact_contact ON verification_contact (contact);
