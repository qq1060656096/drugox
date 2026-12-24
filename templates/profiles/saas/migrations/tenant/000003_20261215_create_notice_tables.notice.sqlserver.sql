-- 图书示例 notice 模块的表：可借订阅、已发出的通知、还书事件的发件箱。文字列用 NVARCHAR，和驱动传参的类型一样。
CREATE TABLE subscriptions (
    id          BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 订阅 ID
    reader_id   BIGINT            NOT NULL,                    -- 读者 ID
    book_id     BIGINT            NOT NULL,                    -- 图书 ID
    status      NVARCHAR(16)      NOT NULL DEFAULT N'waiting', -- waiting 在等，notified 已通知
    closed_id   BIGINT            NOT NULL DEFAULT 0,          -- 在等时是 0，通知后是订阅自己的 ID，见下面的唯一索引
    attempts    INT               NOT NULL DEFAULT 0,          -- 发送失败的次数
    last_error  NVARCHAR(500)     NOT NULL DEFAULT N'',        -- 最后一次发送失败的原因
    created_at  DATETIMEOFFSET(3) NOT NULL,                    -- 订阅时间
    notified_at DATETIMEOFFSET(3) NULL                         -- 通知时间，没通知时为 NULL
);

-- 还书后查在等这本书的读者
CREATE INDEX idx_subscriptions_book ON subscriptions (book_id, status);
-- 每位读者对一本书最多有一条在等的订阅（closed_id 是 0），已通知的不限（closed_id 各不相同）：
-- 同一位读者同时提交几次订阅，只有一次建得出来
CREATE UNIQUE INDEX uk_subscriptions_waiting ON subscriptions (reader_id, book_id, closed_id);

CREATE TABLE notifications (
    id              BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 通知 ID
    event_id        NVARCHAR(64)      NOT NULL, -- 还书事件 ID：return:<借阅记录 ID>
    subscription_id BIGINT            NOT NULL, -- 订阅 ID
    reader_id       BIGINT            NOT NULL, -- 读者 ID
    book_id         BIGINT            NOT NULL, -- 图书 ID
    created_at      DATETIMEOFFSET(3) NOT NULL  -- 发送时间
);

-- 每位读者对同一个事件只有一条通知：重复投递、重试、重放死信都不会多发
CREATE UNIQUE INDEX uk_notifications_event_reader ON notifications (event_id, reader_id);
CREATE INDEX idx_notifications_reader ON notifications (reader_id);

CREATE TABLE notice_outbox (
    id         BIGINT            IDENTITY(1,1) PRIMARY KEY, -- 发件箱 ID，按它的顺序发送
    event_id   NVARCHAR(64)      NOT NULL,             -- 还书事件 ID
    book_id    BIGINT            NOT NULL,             -- 图书 ID
    last_subscription_id BIGINT  NOT NULL DEFAULT 0,   -- 还书时在等这本书的订阅里最大的 ID，只通知到它为止
    created_at DATETIMEOFFSET(3) NOT NULL,             -- 写入时间，和还书在同一个事务里
    sent_at    DATETIMEOFFSET(3) NULL,                 -- 发到队列的时间，没发时为 NULL
    attempts   INT               NOT NULL DEFAULT 0,   -- 发送失败的次数
    last_error NVARCHAR(500)     NOT NULL DEFAULT N''  -- 最后一次发送失败的原因
);

CREATE UNIQUE INDEX uk_notice_outbox_event ON notice_outbox (event_id);
-- 找还没发的事件
CREATE INDEX idx_notice_outbox_pending ON notice_outbox (sent_at, id);
