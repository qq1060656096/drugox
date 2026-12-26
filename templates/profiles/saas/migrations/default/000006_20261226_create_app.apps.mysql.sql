-- 模块 apps 的表：应用、应用之间的依赖、租户的开通记录。由应用的 migrate up 执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时用 go tool drugox migrate new 新增一个迁移。
-- app、app_dependency 是平台的数据，不分租户；tenant_app 按 tenant_id 分租户。
CREATE TABLE app (
    app_id      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '应用 id',
    app_code    VARCHAR(64)     NOT NULL COMMENT '编码，全平台不重复，用在调用地址里；小写字母、数字、下划线；定了不能改',
    app_name    VARCHAR(64)     NOT NULL COMMENT '名字，给人看的，如 商城',
    icon        VARCHAR(255)    NOT NULL DEFAULT '' COMMENT '图标的地址；空串表示用默认图标',
    summary     VARCHAR(128)    NOT NULL DEFAULT '' COMMENT '一句话简介，商店列表里显示',
    detail      TEXT            NULL COMMENT '详细介绍，商店详情页显示；空表示没写',
    sort        INT             NOT NULL DEFAULT 0 COMMENT '商店里排第几，小的在前',
    charge_type TINYINT         NOT NULL DEFAULT 1 COMMENT '收费类型：1 免费，租户自己安装；2 收费，平台开通；改了只影响以后的开通',
    status      TINYINT         NOT NULL DEFAULT 1 COMMENT '状态：1 草稿，2 上架，3 停售，4 停用；只有上架的在商店里显示',
    created_at  DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    updated_at  DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (app_id),
    UNIQUE KEY uk_app_code (app_code)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '应用：租户开通的单位';

CREATE TABLE app_dependency (
    app_id            BIGINT UNSIGNED NOT NULL COMMENT '应用 id，对应 app.app_id',
    depends_on_app_id BIGINT UNSIGNED NOT NULL COMMENT '它依赖的应用 id，对应 app.app_id；租户要先开通这个应用，才能开通 app_id 那个；这个应用不能用时，app_id 那个也不能用',
    created_at        DATETIME(6)     NOT NULL COMMENT '创建时间（UTC），精确到微秒',
    PRIMARY KEY (app_id, depends_on_app_id),
    KEY idx_depends_on (depends_on_app_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '应用依赖哪些应用：不能依赖自己，不能绕成一圈；只有草稿状态的应用能改';

CREATE TABLE tenant_app (
    subscription_id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '开通记录 id',
    tenant_id       BIGINT UNSIGNED NOT NULL COMMENT '租户 id，对应 tenant.tenant_id',
    app_id          BIGINT UNSIGNED NOT NULL COMMENT '应用 id，对应 app.app_id',
    status          TINYINT         NOT NULL DEFAULT 1 COMMENT '状态：1 启用，2 禁用；租户自己改',
    expires_at      DATETIME(6)     NULL COMMENT '到期时间（UTC）；NULL 表示不到期；只有平台能改',
    created_at      DATETIME(6)     NOT NULL COMMENT '开通时间（UTC），精确到微秒',
    updated_at      DATETIME(6)     NOT NULL COMMENT '最后修改时间（UTC），精确到微秒',
    PRIMARY KEY (subscription_id),
    UNIQUE KEY uk_tenant_app (tenant_id, app_id),
    KEY idx_app (app_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '开通记录：哪家租户开通了哪个应用';
