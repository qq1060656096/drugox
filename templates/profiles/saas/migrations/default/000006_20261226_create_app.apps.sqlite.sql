-- 模块 apps 的表：应用、应用之间的依赖、租户的开通记录。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- app、app_dependency 是平台的数据，不分租户；tenant_app 按 tenant_id 分租户。
CREATE TABLE app (
    app_id      INTEGER PRIMARY KEY AUTOINCREMENT, -- 应用 id
    app_code    TEXT     NOT NULL,                 -- 编码，全平台不重复；小写字母、数字、下划线；定了不能改，最长 64 个字符
    app_name    TEXT     NOT NULL,                 -- 名字，给人看的，最长 64 个字符
    icon        TEXT     NOT NULL DEFAULT '',      -- 图标的地址；空串表示用默认图标
    summary     TEXT     NOT NULL DEFAULT '',      -- 一句话简介，商店列表里显示
    detail      TEXT,                              -- 详细介绍，商店详情页显示；NULL 表示没写
    sort        INTEGER  NOT NULL DEFAULT 0,       -- 商店里排第几，小的在前
    charge_type INTEGER  NOT NULL DEFAULT 1,       -- 1 免费，租户自己安装；2 收费，平台开通
    status      INTEGER  NOT NULL DEFAULT 1,       -- 1 草稿，2 上架，3 停售，4 停用；只有上架的在商店里显示
    created_at  DATETIME NOT NULL,                 -- 创建时间（UTC）
    updated_at  DATETIME NOT NULL                  -- 最后修改时间（UTC）
);

CREATE UNIQUE INDEX uk_app_code ON app (app_code);

CREATE TABLE app_dependency (
    app_id            INTEGER  NOT NULL, -- 应用 id，对应 app.app_id
    depends_on_app_id INTEGER  NOT NULL, -- 它依赖的应用 id，对应 app.app_id
    created_at        DATETIME NOT NULL, -- 创建时间（UTC）
    PRIMARY KEY (app_id, depends_on_app_id)
);

CREATE INDEX idx_depends_on ON app_dependency (depends_on_app_id);

CREATE TABLE tenant_app (
    subscription_id INTEGER PRIMARY KEY AUTOINCREMENT, -- 开通记录 id
    tenant_id       INTEGER  NOT NULL,                 -- 租户 id，对应 tenant.tenant_id
    app_id          INTEGER  NOT NULL,                 -- 应用 id，对应 app.app_id
    status          INTEGER  NOT NULL DEFAULT 1,       -- 1 启用，2 禁用；租户自己改
    expires_at      DATETIME,                          -- 到期时间（UTC），NULL 表示不到期；只有平台能改
    created_at      DATETIME NOT NULL,                 -- 开通时间（UTC）
    updated_at      DATETIME NOT NULL                  -- 最后修改时间（UTC）
);

CREATE UNIQUE INDEX uk_tenant_app ON tenant_app (tenant_id, app_id);
CREATE INDEX idx_app ON tenant_app (app_id);
