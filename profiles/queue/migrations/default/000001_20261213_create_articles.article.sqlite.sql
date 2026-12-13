-- 文章保存在本地 SQLite 文件中，首次启动前执行 migrate up。
CREATE TABLE articles (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT     NOT NULL,
    body       TEXT     NOT NULL,
    status     TEXT     NOT NULL DEFAULT 'draft',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE INDEX idx_articles_status ON articles (status);
