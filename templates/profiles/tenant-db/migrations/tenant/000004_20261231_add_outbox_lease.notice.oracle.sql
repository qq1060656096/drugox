-- 发件箱的发送租约到期时间（Unix 毫秒），0 表示未领取。进程退出后过期的事件可以补发。
ALTER TABLE notice_outbox ADD (lease_until_ms NUMBER(19) DEFAULT 0 NOT NULL);
