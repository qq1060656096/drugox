-- 模块 roles 的表：租户的角色、账号分了哪些角色，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 下面注释里说的应用角色和权限点（app_role、app_role_permission）还没做，列先建好。
-- 租户的角色：系统角色、租户自己建的、开通应用时照应用自带的角色建的，都在这里；内部角色和外部角色靠 audience 分开。
CREATE TABLE tenant_role (
    role_id    INTEGER  PRIMARY KEY AUTOINCREMENT, -- 角色 id
    tenant_id  INTEGER  NOT NULL,                  -- 租户 id，对应 tenant.tenant_id
    type       INTEGER  NOT NULL,                  -- 1 系统角色，2 自定义角色，3 应用角色（开通应用时照 app_role 建的，租户不能改、不能删）
    audience   INTEGER  NOT NULL,                  -- 给谁用：1 内部，2 外部，只能分给同类型的账号（见 tenant_account.account_type）；定了不改
    app_id     INTEGER  NOT NULL DEFAULT 0,        -- 哪个应用带的，对应 app.app_id；只有应用角色才填，其余是 0
    code       TEXT     NOT NULL,                  -- 编码，同一个租户、同一种 audience 内不重复；系统角色是 admin；应用角色是「应用编码.角色编码」；自定义角色的不能带点；最长 128 个字符
    name       TEXT     NOT NULL DEFAULT '',       -- 名字，给人看的；应用角色不填，显示时取 app_role 的名字；最长 64 个字符
    created_at DATETIME NOT NULL,                  -- 创建时间（UTC）
    updated_at DATETIME NOT NULL                   -- 最后修改时间（UTC）
);

CREATE UNIQUE INDEX uk_tenant_audience_code ON tenant_role (tenant_id, audience, code);

-- 账号分了哪些角色；取消分配是删行。
CREATE TABLE tenant_account_role (
    tenant_id  INTEGER  NOT NULL, -- 租户 id，对应 tenant.tenant_id
    account_id INTEGER  NOT NULL, -- 账号 id，对应 tenant_account.account_id
    role_id    INTEGER  NOT NULL, -- 角色 id，对应 tenant_role.role_id
    created_at DATETIME NOT NULL, -- 分配时间（UTC）
    PRIMARY KEY (account_id, role_id)
);

CREATE INDEX idx_tenant_account_role_tenant ON tenant_account_role (tenant_id);
CREATE INDEX idx_tenant_account_role_role ON tenant_account_role (role_id);
