-- 图书示例 book 模块的表：馆藏，每个 ISBN 一行。
CREATE TABLE books (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,  -- 图书 ID
    isbn       TEXT     NOT NULL,                   -- 去掉空格和连字符的 ISBN-13
    title      TEXT     NOT NULL,                   -- 书名
    copies     INTEGER  NOT NULL DEFAULT 1,         -- 馆藏册数
    available  INTEGER  NOT NULL DEFAULT 1,         -- 可借册数，借出减 1、还回加 1
    created_at DATETIME NOT NULL,                   -- 登记时间（UTC）
    updated_at DATETIME NOT NULL,                   -- 最后修改时间（UTC）
    CHECK (available >= 0 AND available <= copies)
);

-- ISBN 在馆内唯一：重复登记、重复投递的导入消息都不会多出一本或覆盖原书
CREATE UNIQUE INDEX uk_books_isbn ON books (isbn);
