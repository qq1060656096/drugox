-- 模块 apps 的表：应用、应用之间的依赖、租户的开通记录。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- app、app_dependency 是平台的数据，不分租户；tenant_app 按 tenant_id 分租户。
-- 文字列用 NVARCHAR：驱动把 Go 的字符串都当 NVARCHAR 传，类型一样时才能直接走索引。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE app (
    app_id      BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 应用 id
    app_code    NVARCHAR(64)      NOT NULL,            -- 编码，全平台不重复；小写字母、数字、下划线；定了不能改
    app_name    NVARCHAR(128)     NOT NULL,            -- 名字，给人看的
    icon        NVARCHAR(510)     NOT NULL DEFAULT '', -- 图标的地址；空串表示用默认图标
    summary     NVARCHAR(256)     NOT NULL DEFAULT '', -- 一句话简介，商店列表里显示
    detail      NVARCHAR(MAX)     NULL,                -- 详细介绍，商店详情页显示；NULL 表示没写
    sort        INT               NOT NULL DEFAULT 0,  -- 商店里排第几，小的在前
    charge_type SMALLINT          NOT NULL DEFAULT 1,  -- 1 免费，租户自己安装；2 收费，平台开通
    status      SMALLINT          NOT NULL DEFAULT 1,  -- 1 草稿，2 上架，3 停售，4 停用；只有上架的在商店里显示
    created_at  DATETIMEOFFSET(6) NOT NULL,            -- 创建时间（UTC），精确到微秒
    updated_at  DATETIMEOFFSET(6) NOT NULL             -- 最后修改时间（UTC），精确到微秒
);

CREATE UNIQUE INDEX uk_app_code ON app (app_code);

CREATE TABLE app_dependency (
    app_id            BIGINT            NOT NULL, -- 应用 id，对应 app.app_id
    depends_on_app_id BIGINT            NOT NULL, -- 它依赖的应用 id，对应 app.app_id
    created_at        DATETIMEOFFSET(6) NOT NULL, -- 创建时间（UTC），精确到微秒
    PRIMARY KEY (app_id, depends_on_app_id)
);

CREATE INDEX idx_depends_on ON app_dependency (depends_on_app_id);

CREATE TABLE tenant_app (
    subscription_id BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 开通记录 id
    tenant_id       BIGINT            NOT NULL,           -- 租户 id，对应 tenant.tenant_id
    app_id          BIGINT            NOT NULL,           -- 应用 id，对应 app.app_id
    status          SMALLINT          NOT NULL DEFAULT 1, -- 1 启用，2 禁用；租户自己改
    expires_at      DATETIMEOFFSET(6) NULL,               -- 到期时间（UTC），NULL 表示不到期；只有平台能改
    created_at      DATETIMEOFFSET(6) NOT NULL,           -- 开通时间（UTC），精确到微秒
    updated_at      DATETIMEOFFSET(6) NOT NULL            -- 最后修改时间（UTC），精确到微秒
);

CREATE UNIQUE INDEX uk_tenant_app ON tenant_app (tenant_id, app_id);
CREATE INDEX idx_app ON tenant_app (app_id);
