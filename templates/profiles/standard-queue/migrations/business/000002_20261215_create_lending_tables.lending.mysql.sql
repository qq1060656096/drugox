-- 图书示例 lending 模块的表：读者、借阅记录、本馆的借阅规则。
CREATE TABLE readers (
    id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '读者 ID',
    name         VARCHAR(100)    NOT NULL COMMENT '姓名',
    active_loans INT             NOT NULL DEFAULT 0 COMMENT '借阅未还的数量，借书加 1、还书减 1',
    created_at   DATETIME(3)     NOT NULL COMMENT '登记时间',
    PRIMARY KEY (id),
    CONSTRAINT ck_readers_active_loans CHECK (active_loans >= 0)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE loans (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '借阅记录 ID',
    reader_id   BIGINT UNSIGNED NOT NULL COMMENT '读者 ID',
    book_id     BIGINT UNSIGNED NOT NULL COMMENT '图书 ID',
    borrowed_at DATETIME(3)     NOT NULL COMMENT '借出时间',
    due_at      DATETIME(3)     NOT NULL COMMENT '应还时间：借出时间加借期',
    returned_at DATETIME(3)     NULL COMMENT '还书时间，没还时为 NULL',
    PRIMARY KEY (id),
    KEY idx_loans_reader (reader_id, returned_at)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

-- 借阅规则只有一行（id = 1）
CREATE TABLE lending_policies (
    id         BIGINT UNSIGNED NOT NULL COMMENT '固定为 1',
    max_loans  INT             NOT NULL COMMENT '每位读者最多同时借几本',
    loan_days  INT             NOT NULL COMMENT '借期（天）',
    updated_at DATETIME(3)     NOT NULL COMMENT '最后修改时间',
    PRIMARY KEY (id),
    CONSTRAINT ck_lending_policies CHECK (id = 1 AND max_loans > 0 AND loan_days > 0)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

-- 默认规则：每人最多 5 本、借期 30 天，用 lending policy set 或 PUT /lending/policy 修改
INSERT INTO lending_policies (id, max_loans, loan_days, updated_at) VALUES (1, 5, 30, UTC_TIMESTAMP(3));
