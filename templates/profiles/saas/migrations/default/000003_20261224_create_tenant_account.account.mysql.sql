-- 模块 account 的表：账号，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
CREATE TABLE tenant_account (
    account_id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '账号 ID',
    tenant_id             BIGINT UNSIGNED NOT NULL COMMENT '租户 ID，对应 tenant.tenant_id',
    account_type          TINYINT         NOT NULL COMMENT '1 内部，2 外部；第一版只有 1',
    login_name            VARCHAR(128)    NOT NULL COMMENT '登录名，存小写',
    login_name_type       TINYINT         NOT NULL DEFAULT 0 COMMENT '0 自己起的，1 手机号，2 邮箱',
    code                  VARCHAR(32)     NOT NULL COMMENT '账号编号，每个租户从 00000001 开始',
    password_hash         VARCHAR(255)    NULL COMMENT '密码的 bcrypt，没设密码时为 NULL',
    status                TINYINT         NOT NULL DEFAULT 1 COMMENT '1 启用，2 停用',
    is_del                BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0 没删；删的时候写这一行自己的 account_id，让出登录名和手机号',
    deleted_at            DATETIME(6)     NULL COMMENT '删除时间（UTC），和 is_del 一起改，没删时为 NULL',
    credential_version    INT UNSIGNED    NOT NULL DEFAULT 1 COMMENT '每改一次密码、每停用一次加一；和 token 里的不一样就不认',
    verified_contact_type TINYINT         NULL COMMENT '1 手机号，2 邮箱；没验过时为 NULL',
    verified_contact      VARCHAR(128)    NULL COMMENT '本人收过验证码的手机号或邮箱，没验过时为 NULL',
    created_at            DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at            DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (account_id),
    -- 同一家、同一种类型里登录名不重复；删掉的行 is_del 各不相同，登录名可以再用
    UNIQUE KEY uk_tenant_type_login_name (tenant_id, account_type, login_name, is_del),
    UNIQUE KEY uk_tenant_type_code (tenant_id, account_type, code),
    -- verified_contact 可以为空：唯一键里有一列是 NULL 的行不算重复，所以没验过的账号可以有很多个
    UNIQUE KEY uk_tenant_type_verified_contact (tenant_id, account_type, verified_contact, is_del),
    KEY idx_login_name (login_name, account_type),
    KEY idx_verified_contact (verified_contact, account_type),
    CONSTRAINT ck_tenant_account_deleted CHECK ((is_del = 0 AND deleted_at IS NULL) OR (is_del > 0 AND deleted_at IS NOT NULL))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
