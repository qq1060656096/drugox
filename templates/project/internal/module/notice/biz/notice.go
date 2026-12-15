// Package biz 是可借提醒的业务对象和错误。
//
// 提醒按“至少处理一次、按 (event_id, reader_id) 去重”设计：还书事件可能因为重复投递、重试、
// 重放死信被处理多次，每位读者对同一个事件只会有一条通知；发送失败的读者在下一次处理时补发，已经发过的跳过。
package biz

import (
	"errors"
	"time"
)

var (
	// ErrReaderNotFound 表示读者不存在。
	ErrReaderNotFound = errors.New("notice: reader not found")
	// ErrBookNotFound 表示图书不存在。
	ErrBookNotFound = errors.New("notice: book not found")
)

// 订阅的状态。
const (
	// StatusWaiting 表示在等这本书可借。
	StatusWaiting = "waiting"
	// StatusNotified 表示已经通知过，订阅结束；读者要再等可以重新订阅。
	StatusNotified = "notified"
)

// Subscription 是读者对一本书的可借订阅。
type Subscription struct {
	ID         uint64
	ReaderID   uint64
	BookID     uint64
	Status     string     // StatusWaiting 或 StatusNotified
	Attempts   int        // 发送失败的次数
	LastError  string     // 最后一次发送失败的原因
	CreatedAt  time.Time  // 订阅时间
	NotifiedAt *time.Time // 通知时间，没通知时为 nil
}

// Notification 是发给读者的一条可借通知（模拟发送：只记录，不真的发短信或邮件）。
type Notification struct {
	ID             uint64
	EventID        string // 还书事件 ID：return:<借阅记录 ID>
	SubscriptionID uint64
	ReaderID       uint64
	BookID         uint64
	CreatedAt      time.Time
}

// OutboxEntry 是发件箱里的一条还书事件：在还书的事务里写入，提交后发到队列。
type OutboxEntry struct {
	ID        uint64
	EventID   string // 还书事件 ID，唯一
	BookID    uint64
	CreatedAt time.Time
	SentAt    *time.Time // 发到队列的时间，没发时为 nil
	Attempts  int        // 发送失败的次数
	LastError string     // 最后一次发送失败的原因
}

// Available 是 topic notice.available 上的消息内容（JSON）：一本书从没有可借变成可借。
type Available struct {
	EventID string `json:"event_id"`
	BookID  uint64 `json:"book_id"`
}
