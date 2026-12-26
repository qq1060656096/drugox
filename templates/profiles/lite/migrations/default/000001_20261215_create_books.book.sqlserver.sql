-- 图书示例 book 模块的表：馆藏，每个 ISBN 一行。文字列用 NVARCHAR、NCHAR，和驱动传参的类型一样。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE books (
    id         BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 图书 ID
    isbn       NCHAR(13)         NOT NULL,           -- 去掉空格和连字符的 ISBN-13
    title      NVARCHAR(400)     NOT NULL,           -- 书名
    copies     INT               NOT NULL DEFAULT 1, -- 馆藏册数
    available  INT               NOT NULL DEFAULT 1, -- 可借册数，借出减 1、还回加 1
    created_at DATETIMEOFFSET(3) NOT NULL,           -- 登记时间
    updated_at DATETIMEOFFSET(3) NOT NULL,           -- 最后修改时间
    CONSTRAINT ck_books_available CHECK (available >= 0 AND available <= copies)
);

-- ISBN 在馆内唯一：重复登记、重复投递的导入消息都不会多出一本或覆盖原书
CREATE UNIQUE INDEX uk_books_isbn ON books (isbn);
