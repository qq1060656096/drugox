-- 模块 roles 的表：租户的角色、账号分了哪些角色，按 tenant_id 分租户。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- 下面注释里说的应用角色和权限点（app_role、app_role_permission）还没做，列先建好。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
-- 租户的角色：系统角色、租户自己建的、开通应用时照应用自带的角色建的，都在这里；内部角色和外部角色靠 audience 分开。
CREATE TABLE tenant_role (
    role_id    BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 角色 id
    tenant_id  BIGINT            NOT NULL,                  -- 租户 id，对应 tenant.tenant_id
    type       SMALLINT          NOT NULL,                  -- 1 系统角色，2 自定义角色，3 应用角色（开通应用时照 app_role 建的，租户不能改、不能删）
    audience   SMALLINT          NOT NULL,                  -- 给谁用：1 内部，2 外部，只能分给同类型的账号（见 tenant_account.account_type）；定了不改
    app_id     BIGINT            NOT NULL DEFAULT 0,        -- 哪个应用带的，对应 app.app_id；只有应用角色才填，其余是 0
    code       NVARCHAR(128)     NOT NULL,                  -- 编码，同一个租户、同一种 audience 内不重复；系统角色是 admin；应用角色是「应用编码.角色编码」；自定义角色的不能带点
    name       NVARCHAR(128)     NOT NULL DEFAULT '',       -- 名字，给人看的；应用角色不填，显示时取 app_role 的名字
    created_at DATETIMEOFFSET(6) NOT NULL,                  -- 创建时间（UTC），精确到微秒
    updated_at DATETIMEOFFSET(6) NOT NULL                   -- 最后修改时间（UTC），精确到微秒
);

CREATE UNIQUE INDEX uk_tenant_audience_code ON tenant_role (tenant_id, audience, code);

-- 账号分了哪些角色；取消分配是删行。
CREATE TABLE tenant_account_role (
    tenant_id  BIGINT            NOT NULL, -- 租户 id，对应 tenant.tenant_id
    account_id BIGINT            NOT NULL, -- 账号 id，对应 tenant_account.account_id
    role_id    BIGINT            NOT NULL, -- 角色 id，对应 tenant_role.role_id
    created_at DATETIMEOFFSET(6) NOT NULL, -- 分配时间（UTC），精确到微秒
    PRIMARY KEY (account_id, role_id)
);

CREATE INDEX idx_tenant_account_role_tenant ON tenant_account_role (tenant_id);
CREATE INDEX idx_tenant_account_role_role ON tenant_account_role (role_id);
