-- 文章保存在本地 SQLite 文件中，首次启动前执行 migrate up。
CREATE TABLE articles (
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- 文章 ID
    title      TEXT     NOT NULL,                -- 文章标题
    body       TEXT     NOT NULL,                -- 文章正文
    status     TEXT     NOT NULL DEFAULT 'draft', -- 发布状态：draft 为草稿，published 为已发布
    created_at DATETIME NOT NULL,                -- 创建时间，精确到毫秒
    updated_at DATETIME NOT NULL                 -- 最后更新时间，精确到毫秒
);

CREATE INDEX idx_articles_status ON articles (status);
