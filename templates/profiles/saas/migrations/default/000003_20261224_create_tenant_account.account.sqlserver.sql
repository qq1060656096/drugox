-- 模块 account 的表：账号，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE tenant_account (
    account_id            BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 账号 ID
    tenant_id             BIGINT            NOT NULL,           -- 租户 ID，对应 tenant.tenant_id
    account_type          SMALLINT          NOT NULL,           -- 1 内部，2 外部；第一版只有 1
    login_name            NVARCHAR(256)     NOT NULL,           -- 登录名，存小写
    login_name_type       SMALLINT          NOT NULL DEFAULT 0, -- 0 自己起的，1 手机号，2 邮箱
    code                  NVARCHAR(32)      NOT NULL,           -- 账号编号，每个租户从 00000001 开始
    password_hash         NVARCHAR(255)     NULL,               -- 密码的 bcrypt，没设密码时为 NULL
    status                SMALLINT          NOT NULL DEFAULT 1, -- 1 启用，2 停用
    is_del                BIGINT            NOT NULL DEFAULT 0, -- 0 没删；删的时候写这一行自己的 account_id，让出登录名和手机号
    deleted_at            DATETIMEOFFSET(6) NULL,               -- 删除时间（UTC），和 is_del 一起改，没删时为 NULL
    credential_version    INT               NOT NULL DEFAULT 1, -- 每改一次密码、每停用一次加一；和 token 里的不一样就不认
    verified_contact_type SMALLINT          NULL,               -- 1 手机号，2 邮箱；没验过时为 NULL
    verified_contact      NVARCHAR(256)     NULL,               -- 本人收过验证码的手机号或邮箱，没验过时为 NULL
    created_at            DATETIMEOFFSET(6) NOT NULL,           -- 创建时间（UTC），精确到微秒
    updated_at            DATETIMEOFFSET(6) NOT NULL,           -- 最后修改时间（UTC），精确到微秒
    CONSTRAINT ck_tenant_account_deleted CHECK ((is_del = 0 AND deleted_at IS NULL) OR (is_del > 0 AND deleted_at IS NOT NULL))
);

-- 同一家、同一种类型里登录名不重复；删掉的行 is_del 各不相同，登录名可以再用
CREATE UNIQUE INDEX uk_tenant_type_login_name ON tenant_account (tenant_id, account_type, login_name, is_del);
CREATE UNIQUE INDEX uk_tenant_type_code ON tenant_account (tenant_id, account_type, code);
-- verified_contact 可以为空：SQL Server 的唯一索引把 NULL 当成一样的值，同一家只许有一个没验过的账号，
-- 所以加上条件，只有不为空的行才参加比较
CREATE UNIQUE INDEX uk_tenant_type_verified_contact ON tenant_account (tenant_id, account_type, verified_contact, is_del) WHERE verified_contact IS NOT NULL;
CREATE INDEX idx_login_name ON tenant_account (login_name, account_type);
CREATE INDEX idx_verified_contact ON tenant_account (verified_contact, account_type);
