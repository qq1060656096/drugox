// Package service 是可借提醒的应用层：订阅、发件箱发送（Flush）、处理可借消息（Handle）和还书钩子（Hook）。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/project/internal/module/notice/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/notice/data"
)

// flushBatch 是 Flush 一次最多发送的事件数。
const flushBatch = 100

// Config 是配置段 notice。
type Config struct {
	// PublishAfterCommit 为 true 时还书的事务提交后立刻把发件箱里的事件发到队列；
	// 为 false 时只写发件箱，由任务 notice:relay 发送（演练发件箱和补发）。
	PublishAfterCommit bool `mapstructure:"publish_after_commit"`
	// FailReaderIDs 是演练用的读者 ID：给他们发提醒时模拟失败。
	FailReaderIDs []uint64 `mapstructure:"fail_reader_ids"`
	// FailAttempts 是模拟失败的处理次数：消息第 1~FailAttempts 次处理时失败，之后成功；为 0 时一直失败。
	FailAttempts int `mapstructure:"fail_attempts"`
}

// SubscribeInput 是订阅的输入。
type SubscribeInput struct {
	ReaderID uint64 `json:"reader_id" validate:"required"`
	BookID   uint64 `json:"book_id" validate:"required"`
}

// SubscriptionOutput 是一条订阅。
type SubscriptionOutput struct {
	ID         uint64     `json:"id"`
	ReaderID   uint64     `json:"reader_id"`
	BookID     uint64     `json:"book_id"`
	Status     string     `json:"status"`
	Attempts   int        `json:"attempts"`
	LastError  string     `json:"last_error"`
	CreatedAt  time.Time  `json:"created_at"`
	NotifiedAt *time.Time `json:"notified_at"`
}

// NotificationOutput 是一条通知。
type NotificationOutput struct {
	ID             uint64    `json:"id"`
	EventID        string    `json:"event_id"`
	SubscriptionID uint64    `json:"subscription_id"`
	ReaderID       uint64    `json:"reader_id"`
	BookID         uint64    `json:"book_id"`
	CreatedAt      time.Time `json:"created_at"`
}

// OutboxOutput 是发件箱里的一条事件。
type OutboxOutput struct {
	ID        uint64     `json:"id"`
	EventID   string     `json:"event_id"`
	BookID    uint64     `json:"book_id"`
	CreatedAt time.Time  `json:"created_at"`
	SentAt    *time.Time `json:"sent_at"`
	Attempts  int        `json:"attempts"`
	LastError string     `json:"last_error"`
}

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// Notifier 是可借提醒的应用层。
type Notifier struct {
	store    *data.Store
	producer Producer
	topic    string
	cfg      Config
	log      *slog.Logger
}

// New 返回在业务库 db 上读写、用生产者 p 把事件发到 topic 的 Notifier。log 为 nil 时用 slog.Default()。
func New(db data.DB, p Producer, topic string, cfg Config, log *slog.Logger) *Notifier {
	if log == nil {
		log = slog.Default()
	}
	return &Notifier{store: data.NewStore(db), producer: p, topic: topic, cfg: cfg, log: log}
}

// Subscribe 让读者订阅一本书的可借提醒；已经在等时返回原来的订阅，created 为 false。
func (n *Notifier) Subscribe(ctx context.Context, in SubscribeInput) (out SubscriptionOutput, created bool, err error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return SubscriptionOutput{}, false, err
	}
	sub, created, err := n.store.Subscribe(ctx, in.ReaderID, in.BookID)
	return SubscriptionOutput(sub), created, err
}

// Subscriptions 返回订阅，bookID 不为 0 时只返回这本书的。
func (n *Notifier) Subscriptions(ctx context.Context, bookID uint64) ([]SubscriptionOutput, error) {
	subs, err := n.store.Subscriptions(ctx, bookID)
	return convert(subs, func(s biz.Subscription) SubscriptionOutput { return SubscriptionOutput(s) }), err
}

// Notifications 返回通知，readerID 不为 0 时只返回这位读者的。
func (n *Notifier) Notifications(ctx context.Context, readerID uint64) ([]NotificationOutput, error) {
	ns, err := n.store.Notifications(ctx, readerID)
	return convert(ns, func(x biz.Notification) NotificationOutput { return NotificationOutput(x) }), err
}

// Outbox 返回发件箱里还没发到队列的事件。
func (n *Notifier) Outbox(ctx context.Context) ([]OutboxOutput, error) {
	es, err := n.store.Pending(ctx, flushBatch)
	return convert(es, func(e biz.OutboxEntry) OutboxOutput { return OutboxOutput(e) }), err
}

// Flush 把发件箱里还没发的事件按顺序发到队列，返回发出的条数。一条发送失败时记下原因、停止，留到下次。
// 同一个事件可能被发出多次（如服务和任务 notice:relay 同时发送），消费者按 (event_id, reader_id) 去重。
func (n *Notifier) Flush(ctx context.Context) (int, error) {
	entries, err := n.store.Pending(ctx, flushBatch)
	if err != nil {
		return 0, err
	}
	for i, e := range entries {
		value, err := json.Marshal(biz.Available{EventID: e.EventID, BookID: e.BookID})
		if err != nil {
			return i, err
		}
		if _, err := n.producer.Send(ctx, n.topic, mqueue.Message{Key: Key(ctx, e.BookID), Value: value}); err != nil {
			if merr := n.store.MarkFailed(ctx, e.ID, err); merr != nil {
				n.log.ErrorContext(ctx, "record outbox failure failed", "event_id", e.EventID, "error", merr)
			}
			return i, fmt.Errorf("notice: send %s: %w", e.EventID, err)
		}
		if err := n.store.MarkSent(ctx, e.ID); err != nil {
			return i, fmt.Errorf("notice: mark %s sent: %w", e.EventID, err)
		}
	}
	return len(entries), nil
}

// Key 返回图书 bookID 的可借消息的 key：同一本书的事件在同一个分区里按顺序处理。
// 多租户项目里带上租户 ID（<租户>:book:<id>），不同馆 ID 相同的书不会挤在一起排队。
func Key(ctx context.Context, bookID uint64) string {
	key := "book:" + strconv.FormatUint(bookID, 10)
	if id, ok := mtenant.IDFromContext(ctx); ok {
		key = id + ":" + key
	}
	return key
}

// Handle 处理一条可借消息：给在等这本书的每位读者发提醒（模拟：记一条通知、写一行日志）。
// 已经通知过的读者跳过；有读者发送失败时记下原因、返回错误，由队列重试或进死信，
// 重试和重放死信时只补发失败的读者。内容不合法、租户不存在时返回 mqueue.Permanent。
func (n *Notifier) Handle(ctx context.Context, msg mqueue.TopicMessage) error {
	var av biz.Available
	if err := json.Unmarshal(msg.Value, &av); err != nil || av.EventID == "" || av.BookID == 0 {
		return mqueue.Permanent(fmt.Errorf("notice: invalid message %q", msg.Value))
	}
	subs, err := n.store.Waiting(ctx, av.BookID)
	if errors.Is(err, bizdb.ErrUnknownTenant) {
		return mqueue.Permanent(err)
	}
	if err != nil {
		return err
	}
	var failed []uint64
	for _, sub := range subs {
		if n.simulateFailure(sub.ReaderID, msg.Attempt) {
			cause := fmt.Errorf("simulated failure for reader %d on attempt %d (notice.fail_reader_ids)", sub.ReaderID, msg.Attempt)
			if err := n.store.RecordFailure(ctx, sub.ID, cause); err != nil {
				return err
			}
			failed = append(failed, sub.ReaderID)
			continue
		}
		sent, err := n.store.Notify(ctx, sub, av.EventID)
		if err != nil {
			return err
		}
		if sent {
			n.log.InfoContext(ctx, "book available notice sent (simulated)", "event_id", av.EventID, "book_id", av.BookID, "reader_id", sub.ReaderID)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("notice: %s: failed to notify readers %v of %d", av.EventID, failed, len(subs))
	}
	return nil
}

// simulateFailure 报告按演练配置给读者 readerID 发提醒时是否模拟失败。
func (n *Notifier) simulateFailure(readerID uint64, attempt int) bool {
	return slices.Contains(n.cfg.FailReaderIDs, readerID) && (n.cfg.FailAttempts == 0 || attempt <= n.cfg.FailAttempts)
}

// Hook 返回接到 lending 模块的还书钩子：可借册数从 0 变成 1 时，在还书的事务里把事件写进发件箱；
// 提交后按 PublishAfterCommit 立刻发送，发送失败时留在发件箱里，由任务 notice:relay 补发。
func (n *Notifier) Hook() event.Hook { return returnHook{n} }

type returnHook struct{ n *Notifier }

func (h returnHook) Returned(_ context.Context, tx *gorm.DB, ev event.Return) error {
	if ev.Available != 1 {
		return nil
	}
	return data.AddOutbox(tx, ev)
}

func (h returnHook) Committed(ctx context.Context, ev event.Return) {
	if ev.Available != 1 || !h.n.cfg.PublishAfterCommit {
		return
	}
	if _, err := h.n.Flush(ctx); err != nil {
		h.n.log.WarnContext(ctx, "send outbox after return failed; run job notice:relay to retry", "loan_id", ev.LoanID, "error", err)
	}
}

// convert 把 items 逐个转换。
func convert[T, U any](items []T, f func(T) U) []U {
	out := make([]U, len(items))
	for i, it := range items {
		out[i] = f(it)
	}
	return out
}
