-- 文章表，在每个租户库里各建一份。由应用的 migrate up 在 business 分组的每个租户库上各执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时新增一个迁移。
-- body 最长 20000 个字符，utf8mb4 下可能超过 TEXT 的 65535 字节，所以用 MEDIUMTEXT。
CREATE TABLE articles (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '文章 ID',
    title      VARCHAR(200)    NOT NULL COMMENT '文章标题',
    body       MEDIUMTEXT      NOT NULL COMMENT '文章正文',
    status     VARCHAR(16)     NOT NULL DEFAULT 'draft' COMMENT '发布状态：draft 为草稿，published 为已发布',
    created_at DATETIME(3)     NOT NULL COMMENT '创建时间，精确到毫秒',
    updated_at DATETIME(3)     NOT NULL COMMENT '最后更新时间，精确到毫秒',
    PRIMARY KEY (id),
    KEY idx_articles_status (status)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '文章';
