package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/biz"
)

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

// Drill 返回配置里的演练开关，交给 biz.NewNoticeUsecase。
func (c Config) Drill() biz.Drill {
	return biz.Drill{ReaderIDs: c.FailReaderIDs, Attempts: c.FailAttempts}
}

// CreateSubscriptionInput 是 CreateSubscription 的输入：哪位读者订阅哪本书。由 biz.NoticeUsecase.CreateSubscription 校验。
type CreateSubscriptionInput struct {
	// ReaderID 是读者 ID，必填。
	ReaderID uint64 `json:"reader_id"`
	// BookID 是图书 ID，必填。
	BookID uint64 `json:"book_id"`
}

// ListOutboxInput 是 ListOutbox 的输入：要发件箱里的哪些事件。
type ListOutboxInput struct {
	// All 为 true 时返回最近的事件，已经发出的也算（SentAt 是发出的时间）；为 false 时只返回还没发出的。
	All bool `json:"all"`
}

// SubscriptionOutput 是返回给调用方的一条订阅。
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

// NotificationOutput 是返回给调用方的一条通知。
type NotificationOutput struct {
	ID             uint64    `json:"id"`
	EventID        string    `json:"event_id"`
	SubscriptionID uint64    `json:"subscription_id"`
	ReaderID       uint64    `json:"reader_id"`
	BookID         uint64    `json:"book_id"`
	CreatedAt      time.Time `json:"created_at"`
}

// OutboxEntryOutput 是返回给调用方的发件箱里的一条事件。
type OutboxEntryOutput struct {
	ID                 uint64     `json:"id"`
	EventID            string     `json:"event_id"`
	BookID             uint64     `json:"book_id"`
	LastSubscriptionID uint64     `json:"last_subscription_id"`
	CreatedAt          time.Time  `json:"created_at"`
	SentAt             *time.Time `json:"sent_at"`
	Attempts           int        `json:"attempts"`
	LastError          string     `json:"last_error"`
}

// CreateSubscriptionOutput 是 CreateSubscription 的输出：订阅，嵌入的 SubscriptionOutput 在 JSON 里平铺。
type CreateSubscriptionOutput struct {
	SubscriptionOutput
	// Created 为 false 时读者已经在等这本书，SubscriptionOutput 是原来的订阅。不写进 JSON，HTTP 接口用状态码区分。
	Created bool `json:"-"`
}

// ListSubscriptionOutput 是 ListSubscription 的输出：订阅，按 ID 排序。
type ListSubscriptionOutput struct {
	Items []SubscriptionOutput `json:"items"`
}

// ListNotificationOutput 是 ListNotification 的输出：通知，按 ID 排序。
type ListNotificationOutput struct {
	Items []NotificationOutput `json:"items"`
}

// ListOutboxOutput 是 ListOutbox 的输出：发件箱里的事件，按 ID 排序。
type ListOutboxOutput struct {
	Items []OutboxEntryOutput `json:"items"`
}

// toSubscriptionOutput 把 biz.Subscription 转成 SubscriptionOutput。两者字段相同，可以直接转换。
func toSubscriptionOutput(s *biz.Subscription) SubscriptionOutput { return SubscriptionOutput(*s) }

// toNotificationOutput 把 biz.Notification 转成 NotificationOutput。两者字段相同，可以直接转换。
func toNotificationOutput(n *biz.Notification) NotificationOutput { return NotificationOutput(*n) }

// toOutboxEntryOutput 把 biz.OutboxEntry 转成 OutboxEntryOutput。两者字段相同，可以直接转换。
func toOutboxEntryOutput(e *biz.OutboxEntry) OutboxEntryOutput { return OutboxEntryOutput(*e) }

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// NoticeService 是可借提醒的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口和任务 notice:relay 使用。
type NoticeService struct {
	tenancy  idb.Tenancy
	uc       *biz.NoticeUsecase
	producer Producer
	topic    string
	cfg      Config
	log      *slog.Logger
}

// NewNoticeService 返回调用 uc、用生产者 p 把可借事件发到 topic 的 NoticeService。cfg 里只用 PublishAfterCommit，
// 演练开关在创建 uc 时用 cfg.Drill() 传入。log 为 nil 时用 slog.Default()。
func NewNoticeService(uc *biz.NoticeUsecase, p Producer, topic string, cfg Config, log *slog.Logger, tenancy idb.Tenancy) *NoticeService {
	if log == nil {
		log = slog.Default()
	}
	return &NoticeService{tenancy: tenancy, uc: uc, producer: p, topic: topic, cfg: cfg, log: log}
}

// CreateSubscription 让读者订阅一本书的可借提醒；已经在等时返回原来的订阅，Created 为 false。
func (s *NoticeService) CreateSubscription(ctx context.Context, in *CreateSubscriptionInput) (*CreateSubscriptionOutput, error) {
	var sub *biz.Subscription
	var created bool
	err := s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		sub, created, err = s.uc.CreateSubscription(txCtx, biz.CreateSubscriptionParams{ReaderID: in.ReaderID, BookID: in.BookID})
		return err
	})
	if err != nil {
		return nil, err
	}
	return &CreateSubscriptionOutput{SubscriptionOutput: toSubscriptionOutput(sub), Created: created}, nil
}

// ListSubscription 返回订阅，bookID 不为 0 时只返回这本书的。
func (s *NoticeService) ListSubscription(ctx context.Context, bookID uint64) (*ListSubscriptionOutput, error) {
	subs, err := s.uc.ListSubscription(ctx, bookID)
	if err != nil {
		return nil, err
	}
	return &ListSubscriptionOutput{Items: convert(subs, toSubscriptionOutput)}, nil
}

// ListNotification 返回通知，readerID 不为 0 时只返回这位读者的。
func (s *NoticeService) ListNotification(ctx context.Context, readerID uint64) (*ListNotificationOutput, error) {
	ns, err := s.uc.ListNotification(ctx, readerID)
	if err != nil {
		return nil, err
	}
	return &ListNotificationOutput{Items: convert(ns, toNotificationOutput)}, nil
}

// ListOutbox 返回发件箱里还没发到队列的事件，in.All 为 true 时返回最近的事件、已经发出的也算；最多 100 条。
func (s *NoticeService) ListOutbox(ctx context.Context, in *ListOutboxInput) (*ListOutboxOutput, error) {
	es, err := s.uc.ListOutbox(ctx, biz.ListOutboxParams{All: in.All})
	if err != nil {
		return nil, err
	}
	return &ListOutboxOutput{Items: convert(es, toOutboxEntryOutput)}, nil
}

// FlushOutbox 把发件箱里还没发的事件按顺序发到队列，返回发出的条数，一次最多 100 条（biz.NoticeUsecase.ListOutbox
// 返回的条数）。一条发送失败时记下原因、停止，留到下次。
// 同一个事件可能被发出多次（如服务和任务 notice:relay 同时发送），消费者按 (event_id, reader_id) 去重。
func (s *NoticeService) FlushOutbox(ctx context.Context) (int, error) {
	entries, err := s.uc.ListOutbox(ctx, biz.ListOutboxParams{})
	if err != nil {
		return 0, err
	}
	for i, e := range entries {
		value, err := json.Marshal(BookAvailableEvent{EventID: e.EventID, BookID: e.BookID, LastSubscriptionID: &e.LastSubscriptionID})
		if err != nil {
			return i, err
		}
		if _, err := s.producer.Send(ctx, s.topic, mqueue.Message{Key: Key(ctx, e.BookID), Value: value}); err != nil {
			if merr := s.uc.MarkOutboxFailed(ctx, e.ID, err); merr != nil {
				s.log.ErrorContext(ctx, "record outbox failure failed", "event_id", e.EventID, "error", merr)
			}
			return i, fmt.Errorf("notice: send %s: %w", e.EventID, err)
		}
		if err := s.uc.MarkOutboxSent(ctx, e.ID); err != nil {
			return i, fmt.Errorf("notice: mark %s sent: %w", e.EventID, err)
		}
	}
	return len(entries), nil
}

// Key 返回图书 bookID 的可借消息的 key：同一本书的事件在同一个分区里按顺序处理。
// 多租户项目里带上租户 ID（<租户>:book:<id>），不同馆 ID 相同的书不会挤在一起排队。
func Key(ctx context.Context, bookID uint64) string {
	key := "book:" + strconv.FormatUint(bookID, 10)
	if id, err := mtenant.ID(ctx); err == nil {
		key = id + ":" + key
	}
	return key
}

// BookAvailableEvent 是可借事件：FlushOutbox 把发件箱里的事件以 JSON 发到队列，本模块的消费组处理它。
// json 标签名也是校验错误里的字段名。
type BookAvailableEvent struct {
	// EventID 是事件 ID，通知读者时按 (event_id, reader_id) 去重。
	EventID string `json:"event_id" validate:"required"`
	// BookID 是变成可借的图书。
	BookID uint64 `json:"book_id" validate:"required"`
	// LastSubscriptionID 是还书时在等这本书的订阅里最大的 ID，没人在等时是 0：只通知 ID 不超过它的订阅，
	// 事件重试、重放死信时不会碰还书之后才来的订阅。用指针分清 0 和没有这一项：没有时不知道该通知谁，
	// 当成 0 会谁都不通知却算处理成功，所以返回错误，让消息进死信。
	LastSubscriptionID *uint64 `json:"last_subscription_id" validate:"required"`
}

// HandleBookAvailable 处理一条可借事件（biz.NoticeUsecase.NotifySubscribers）：给还书时在等这本书的每位读者发提醒。
// attempt 是这条消息第几次处理（mqueue.TopicMessage 的 Attempt），演练开关按它模拟失败。消费者（entry.Consumer）
// 把消息解码后调用它。事件不合法时返回 *mvalid.Error，租户有问题时返回 idb.ErrUnknownTenant，由 entry 转成
// 直接进死信；有读者发送失败时返回错误，由队列重试或进死信，重试和重放死信时只补发失败的读者。
func (s *NoticeService) HandleBookAvailable(ctx context.Context, ev *BookAvailableEvent, attempt int) error {
	if err := mvalid.Validate(ctx, ev); err != nil {
		return err
	}
	return s.uc.NotifySubscribers(ctx, &biz.Available{EventID: ev.EventID, BookID: ev.BookID, LastSubscriptionID: *ev.LastSubscriptionID}, attempt, s.saveNotification)
}

// saveNotification 按读者分别提交，某位读者失败时保留其他读者已经收到的通知。
func (s *NoticeService) saveNotification(ctx context.Context, sub *biz.Subscription, eventID string) (bool, error) {
	var sent bool
	err := s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		sent, err = s.uc.SaveNotification(txCtx, sub, eventID)
		return err
	})
	return sent && err == nil, err
}

// ReturnHook 返回接到 lending 模块的还书钩子：可借册数从 0 变成 1 时，在还书的事务里把事件写进发件箱
// （biz.NoticeUsecase.RecordReturn）；提交后按 PublishAfterCommit 立刻发送，发送失败时留在发件箱里，由任务 notice:relay 补发。
func (s *NoticeService) ReturnHook() event.Hook { return returnHook{s} }

type returnHook struct{ s *NoticeService }

func (h returnHook) Returned(ctx context.Context, ev event.Return) error {
	return h.s.uc.RecordReturn(ctx, ev)
}

func (h returnHook) Committed(ctx context.Context, ev event.Return) {
	if !biz.BookBecameAvailable(ev) || !h.s.cfg.PublishAfterCommit {
		return
	}
	if _, err := h.s.FlushOutbox(ctx); err != nil {
		h.s.log.WarnContext(ctx, "send outbox after return failed; run job notice:relay to retry", "loan_id", ev.LoanID, "error", err)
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
