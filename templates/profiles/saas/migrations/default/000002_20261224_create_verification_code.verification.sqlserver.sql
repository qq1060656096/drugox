-- 模块 verification 的表：发出去的验证码，每个号最近一次是什么时候发的。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE verification_code (
    verification_code_id BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 验证码 ID
    contact_type         SMALLINT          NOT NULL,           -- 1 手机号，2 邮箱
    contact              NVARCHAR(256)     NOT NULL,           -- 整理过的手机号或邮箱
    purpose              SMALLINT          NOT NULL,           -- 用途：1 注册租户；2 找回密码、3 找回租户编号、4 登录、5 换号先不用
    code_hash            NVARCHAR(64)      NOT NULL,           -- 验证码的 SHA-256，十六进制小写；不存明文
    fail_count           SMALLINT          NOT NULL DEFAULT 0, -- 试了几次没对上，到 5 次作废
    expires_at           DATETIMEOFFSET(6) NOT NULL,           -- 过期时间（UTC），发出后 10 分钟
    used_at              DATETIMEOFFSET(6) NULL,               -- 用掉的时间（UTC），没用时为 NULL
    created_at           DATETIMEOFFSET(6) NOT NULL            -- 发出时间（UTC），精确到微秒
);

-- 找一个号最近发的验证码
CREATE INDEX idx_contact_purpose ON verification_code (contact, purpose, created_at);
-- 清理过期的
CREATE INDEX idx_expires_at ON verification_code (expires_at);

-- 一个号一行。同一个号 60 秒只能发一次：发之前先改这一行，几个请求同时来也只有一个改得到
CREATE TABLE verification_contact (
    verification_contact_id BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 号的 ID
    contact                 NVARCHAR(256)     NOT NULL, -- 整理过的手机号或邮箱
    sent_at                 DATETIMEOFFSET(6) NOT NULL  -- 最近一次给它发验证码的时间（UTC），不分用途
);

CREATE UNIQUE INDEX uk_contact ON verification_contact (contact);
