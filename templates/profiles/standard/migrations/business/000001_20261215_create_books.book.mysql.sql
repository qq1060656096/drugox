-- 图书示例 book 模块的表：馆藏，每个 ISBN 一行。
CREATE TABLE books (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '图书 ID',
    isbn       CHAR(13)        NOT NULL COMMENT '去掉空格和连字符的 ISBN-13',
    title      VARCHAR(200)    NOT NULL COMMENT '书名',
    copies     INT             NOT NULL DEFAULT 1 COMMENT '馆藏册数',
    available  INT             NOT NULL DEFAULT 1 COMMENT '可借册数，借出减 1、还回加 1',
    created_at DATETIME(3)     NOT NULL COMMENT '登记时间',
    updated_at DATETIME(3)     NOT NULL COMMENT '最后修改时间',
    PRIMARY KEY (id),
    UNIQUE KEY uk_books_isbn (isbn),
    CONSTRAINT ck_books_available CHECK (available >= 0 AND available <= copies)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
