-- 图书示例 notice 模块的表：可借订阅、已发出的通知、还书事件的发件箱。
CREATE TABLE subscriptions (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '订阅 ID',
    reader_id   BIGINT UNSIGNED NOT NULL COMMENT '读者 ID',
    book_id     BIGINT UNSIGNED NOT NULL COMMENT '图书 ID',
    status      VARCHAR(16)     NOT NULL DEFAULT 'waiting' COMMENT 'waiting 在等，notified 已通知',
    closed_id   BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '在等时是 0，通知后是订阅自己的 ID，见唯一索引 uk_subscriptions_waiting',
    attempts    INT             NOT NULL DEFAULT 0 COMMENT '发送失败的次数',
    last_error  VARCHAR(500)    NOT NULL DEFAULT '' COMMENT '最后一次发送失败的原因',
    created_at  DATETIME(3)     NOT NULL COMMENT '订阅时间',
    notified_at DATETIME(3)     NULL COMMENT '通知时间，没通知时为 NULL',
    PRIMARY KEY (id),
    -- 每位读者对一本书最多有一条在等的订阅（closed_id 是 0），已通知的不限（closed_id 各不相同）
    UNIQUE KEY uk_subscriptions_waiting (reader_id, book_id, closed_id),
    KEY idx_subscriptions_book (book_id, status)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE notifications (
    id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '通知 ID',
    event_id        VARCHAR(64)     NOT NULL COMMENT '还书事件 ID：return:<借阅记录 ID>',
    subscription_id BIGINT UNSIGNED NOT NULL COMMENT '订阅 ID',
    reader_id       BIGINT UNSIGNED NOT NULL COMMENT '读者 ID',
    book_id         BIGINT UNSIGNED NOT NULL COMMENT '图书 ID',
    created_at      DATETIME(3)     NOT NULL COMMENT '发送时间',
    PRIMARY KEY (id),
    -- 每位读者对同一个事件只有一条通知：重复投递、重试、重放死信都不会多发
    UNIQUE KEY uk_notifications_event_reader (event_id, reader_id),
    KEY idx_notifications_reader (reader_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE notice_outbox (
    id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '发件箱 ID，按它的顺序发送',
    event_id   VARCHAR(64)     NOT NULL COMMENT '还书事件 ID',
    book_id    BIGINT UNSIGNED NOT NULL COMMENT '图书 ID',
    last_subscription_id BIGINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '还书时在等这本书的订阅里最大的 ID，只通知到它为止',
    created_at DATETIME(3)     NOT NULL COMMENT '写入时间，和还书在同一个事务里',
    sent_at    DATETIME(3)     NULL COMMENT '发到队列的时间，没发时为 NULL',
    attempts   INT             NOT NULL DEFAULT 0 COMMENT '发送失败的次数',
    last_error VARCHAR(500)    NOT NULL DEFAULT '' COMMENT '最后一次发送失败的原因',
    PRIMARY KEY (id),
    UNIQUE KEY uk_notice_outbox_event (event_id),
    KEY idx_notice_outbox_pending (sent_at, id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
