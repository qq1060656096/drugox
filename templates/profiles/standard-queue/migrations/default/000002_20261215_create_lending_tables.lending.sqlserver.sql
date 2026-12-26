-- 图书示例 lending 模块的表：读者、借阅记录、本馆的借阅规则。文字列用 NVARCHAR，和驱动传参的类型一样。
-- NVARCHAR(n) 的 n 按 UTF-16 的单元数算，一个 emoji 占两个，接收用户输入的列按字数上限的两倍建。
CREATE TABLE readers (
    id           BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 读者 ID
    name         NVARCHAR(200)     NOT NULL,           -- 姓名
    active_loans INT               NOT NULL DEFAULT 0, -- 借阅未还的数量，借书加 1、还书减 1
    created_at   DATETIMEOFFSET(3) NOT NULL,           -- 登记时间
    CONSTRAINT ck_readers_active_loans CHECK (active_loans >= 0)
);

CREATE TABLE loans (
    id          BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 借阅记录 ID
    reader_id   BIGINT            NOT NULL, -- 读者 ID
    book_id     BIGINT            NOT NULL, -- 图书 ID
    borrowed_at DATETIMEOFFSET(3) NOT NULL, -- 借出时间
    due_at      DATETIMEOFFSET(3) NOT NULL, -- 应还时间：借出时间加借期
    returned_at DATETIMEOFFSET(3) NULL      -- 还书时间，没还时为 NULL
);

-- 按读者查借阅记录
CREATE INDEX idx_loans_reader ON loans (reader_id, returned_at);

-- 借阅规则只有一行（id = 1）
CREATE TABLE lending_policies (
    id         BIGINT            PRIMARY KEY, -- 固定为 1
    max_loans  INT               NOT NULL,    -- 每位读者最多同时借几本
    loan_days  INT               NOT NULL,    -- 借期（天）
    updated_at DATETIMEOFFSET(3) NOT NULL,    -- 最后修改时间
    CONSTRAINT ck_lending_policies CHECK (id = 1 AND max_loans > 0 AND loan_days > 0)
);

-- 默认规则：每人最多 5 本、借期 30 天，用 lending policy set 或 PUT /lending/policy 修改
INSERT INTO lending_policies (id, max_loans, loan_days, updated_at) VALUES (1, 5, 30, SYSDATETIMEOFFSET());
