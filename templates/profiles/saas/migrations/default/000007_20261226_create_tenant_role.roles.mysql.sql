-- 模块 roles 的表：租户的角色、账号分了哪些角色，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 下面注释里说的应用角色和权限点（app_role、app_role_permission）还没做，列先建好。
CREATE TABLE tenant_role (
    role_id    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '角色 id',
    tenant_id  BIGINT UNSIGNED NOT NULL COMMENT '租户 id，对应 tenant.tenant_id',
    type       TINYINT         NOT NULL COMMENT '类型：1 系统角色，2 自定义角色，3 应用角色（开通应用时照 app_role 建的，租户不能改、不能删）',
    audience   TINYINT         NOT NULL COMMENT '给谁用：1 内部，只能分给内部账号；2 外部，只能分给外部账号；取值和 tenant_account.account_type 一样；系统角色、自定义角色都是 1；应用角色照 app_role.audience 填；定了不改',
    app_id     BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '哪个应用带的，对应 app.app_id；只有应用角色才填，其余是 0；一个角色只归一个应用，别的应用要用它，就把自己的权限点勾进它在 app_role_permission 里的那一份',
    code       VARCHAR(128)    NOT NULL COMMENT '编码，同一个租户、同一种「给谁用」内不重复；系统角色是 admin；应用角色是「应用编码.角色编码」，如 shop.customer，点后面那一段加上 app_id 就能在 app_role 里找到应用上定的那个角色；自定义角色的不能带点',
    name       VARCHAR(64)     NOT NULL DEFAULT '' COMMENT '名字，给人看的，如 客服；应用角色不填，显示时取 app_role 的名字',
    created_at DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (role_id),
    UNIQUE KEY uk_tenant_audience_code (tenant_id, audience, code)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '租户的角色：系统角色、租户自己建的、开通应用时照应用自带的角色建的，都在这里；内部角色和外部角色靠 audience 分开';

CREATE TABLE tenant_account_role (
    tenant_id  BIGINT UNSIGNED NOT NULL COMMENT '租户 id，对应 tenant.tenant_id',
    account_id BIGINT UNSIGNED NOT NULL COMMENT '账号 id，对应 tenant_account.account_id',
    role_id    BIGINT UNSIGNED NOT NULL COMMENT '角色 id，对应 tenant_role.role_id',
    created_at DATETIME(6)     NOT NULL COMMENT '分配时间（UTC），精确到微秒',
    PRIMARY KEY (account_id, role_id),
    KEY idx_tenant_account_role_tenant (tenant_id),
    KEY idx_tenant_account_role_role (role_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '账号分了哪些角色；取消分配是删行';
