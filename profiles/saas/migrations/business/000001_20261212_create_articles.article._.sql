-- 文章表，在每个租户库里各建一份。由应用的 migrate up 在 business 分组的每个租户库上各执行一次，文件名和规则见 mmigrate 包；
-- 已经执行过的迁移不要再改，改表结构时新增一个迁移。
-- body 最长 20000 个字符，utf8mb4 下可能超过 TEXT 的 65535 字节，所以用 MEDIUMTEXT。
CREATE TABLE articles (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    title      VARCHAR(200)    NOT NULL,
    body       MEDIUMTEXT      NOT NULL,
    status     VARCHAR(16)     NOT NULL DEFAULT 'draft' COMMENT 'draft: 草稿, published: 已发布',
    created_at DATETIME(3)     NOT NULL,
    updated_at DATETIME(3)     NOT NULL,
    PRIMARY KEY (id),
    KEY idx_articles_status (status)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci COMMENT = '文章';
