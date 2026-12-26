-- 模块 employees 的表：员工资料，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 登录用的账号在 tenant_account，停用只记在账号上。
CREATE TABLE tenant_employee (
    employee_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '员工 id',
    tenant_id   BIGINT UNSIGNED NOT NULL COMMENT '租户 id，对应 tenant.tenant_id',
    account_id  BIGINT UNSIGNED NOT NULL COMMENT '他登录用的账号，对应 tenant_account.account_id；一个账号只对一个员工',
    name        VARCHAR(64)     NOT NULL COMMENT '姓名',
    mobile      VARCHAR(32)     NOT NULL DEFAULT '' COMMENT '手机号，整理过的；只是联系方式',
    email       VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '邮箱，小写；只是联系方式',
    position    VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '职务',
    created_at  DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at  DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    is_del      BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '0 没删；删的时候写这一行自己的 employee_id',
    deleted_at  DATETIME(6)     NULL COMMENT '删除时间（UTC），和 is_del 一起改，没删时为 NULL',
    PRIMARY KEY (employee_id),
    -- 一个账号只对一个没删的员工；删掉的行 is_del 各不相同
    UNIQUE KEY uk_tenant_employee_account (account_id, is_del),
    KEY idx_tenant_employee_tenant (tenant_id, is_del),
    CONSTRAINT ck_tenant_employee_deleted CHECK ((is_del = 0 AND deleted_at IS NULL) OR (is_del > 0 AND deleted_at IS NOT NULL))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '员工资料：一个没删的账号只对一个员工';
