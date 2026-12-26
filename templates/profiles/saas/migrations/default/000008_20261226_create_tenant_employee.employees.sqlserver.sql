-- 模块 employees 的表：员工资料，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 登录用的账号在 tenant_account，停用只记在账号上。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE tenant_employee (
    employee_id BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 员工 id
    tenant_id   BIGINT            NOT NULL,                  -- 租户 id，对应 tenant.tenant_id
    account_id  BIGINT            NOT NULL,                  -- 他登录用的账号，对应 tenant_account.account_id
    name        NVARCHAR(128)     NOT NULL,                  -- 姓名
    mobile      NVARCHAR(32)      NOT NULL DEFAULT '',       -- 手机号，整理过的；只是联系方式
    email       NVARCHAR(256)     NOT NULL DEFAULT '',       -- 邮箱，小写；只是联系方式
    position    NVARCHAR(256)     NOT NULL DEFAULT '',       -- 职务
    created_at  DATETIMEOFFSET(6) NOT NULL,                  -- 创建时间（UTC），精确到微秒
    updated_at  DATETIMEOFFSET(6) NOT NULL,                  -- 最后修改时间（UTC），精确到微秒
    is_del      BIGINT            NOT NULL DEFAULT 0,        -- 0 没删；删的时候写这一行自己的 employee_id
    deleted_at  DATETIMEOFFSET(6) NULL,                      -- 删除时间（UTC），和 is_del 一起改，没删时为 NULL
    CONSTRAINT ck_tenant_employee_deleted CHECK ((is_del = 0 AND deleted_at IS NULL) OR (is_del > 0 AND deleted_at IS NOT NULL))
);

-- 一个账号只对一个没删的员工；删掉的行 is_del 各不相同
CREATE UNIQUE INDEX uk_tenant_employee_account ON tenant_employee (account_id, is_del);
CREATE INDEX idx_tenant_employee_tenant ON tenant_employee (tenant_id, is_del);
