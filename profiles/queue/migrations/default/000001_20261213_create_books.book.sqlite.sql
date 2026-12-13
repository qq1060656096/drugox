-- 消费者每次只插入一本书，用 ISBN 唯一约束消除重试和重复提交产生的重复记录。
CREATE TABLE books (
    id         INTEGER PRIMARY KEY AUTOINCREMENT, -- 图书 ID，供 HTTP 和命令行查询
    isbn       TEXT     NOT NULL UNIQUE,          -- 不含空格或连字符的 ISBN-13，同时用作消息 key
    title      TEXT     NOT NULL,                 -- 书名，重复导入不覆盖现有值
    created_at DATETIME NOT NULL,                 -- 首次入库时间（UTC）
    updated_at DATETIME NOT NULL                  -- 最后修改时间（UTC）
);
