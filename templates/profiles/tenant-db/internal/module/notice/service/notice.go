package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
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
	All  bool `json:"all"`
	Page int  `json:"page"`
	Size int  `json:"size"`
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
	Items   []OutboxEntryOutput `json:"items"`
	Total   int64               `json:"total"`
	Page    int                 `json:"page"`
	Size    int                 `json:"size"`
	HasMore bool                `json:"has_more"`
}

// OutboxStatusOutput 是待发事件总数、其中失败过的条数和最早一条的等待时间。
type OutboxStatusOutput struct {
	Pending              int64      `json:"pending"`
	Failed               int64      `json:"failed"`
	OldestPendingAt      *time.Time `json:"oldest_pending_at"`
	OldestPendingSeconds int64      `json:"oldest_pending_seconds"`
}

// toSubscriptionOutput 把 biz.Subscription 转成 SubscriptionOutput。两者字段相同，可以直接转换。
func toSubscriptionOutput(s *biz.Subscription) SubscriptionOutput { return SubscriptionOutput(*s) }

// toNotificationOutput 把 biz.Notification 转成 NotificationOutput。两者字段相同，可以直接转换。
func toNotificationOutput(n *biz.Notification) NotificationOutput { return NotificationOutput(*n) }

// toOutboxEntryOutput 把 biz.OutboxEntry 转成 OutboxEntryOutput。两者字段相同，可以直接转换。
func toOutboxEntryOutput(e *biz.OutboxEntry) OutboxEntryOutput { return OutboxEntryOutput(*e) }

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

// ListOutbox 返回一页待发事件，All 时包含已发事件。
func (s *NoticeService) ListOutbox(ctx context.Context, in *ListOutboxInput) (*ListOutboxOutput, error) {
	page, err := s.uc.ListOutbox(ctx, biz.ListOutboxParams(*in))
	if err != nil {
		return nil, err
	}
	return &ListOutboxOutput{Items: convert(page.Items, toOutboxEntryOutput), Total: page.Total,
		Page: page.Page, Size: page.Size, HasMore: page.HasMore}, nil
}

// OutboxStatus 查看当前库中尚未确认已发送的事件。
func (s *NoticeService) OutboxStatus(ctx context.Context) (*OutboxStatusOutput, error) {
	status, err := s.uc.OutboxStatus(ctx)
	if err != nil {
		return nil, err
	}
	out := &OutboxStatusOutput{Pending: status.Pending, Failed: status.Failed, OldestPendingAt: status.OldestPendingAt}
	if status.OldestPendingAt != nil {
		out.OldestPendingSeconds = max(0, int64(time.Since(*status.OldestPendingAt)/time.Second))
	}
	return out, nil
}

// convert 逐项转换，空列表编码成 JSON 数组。
func convert[T, U any](items []T, f func(T) U) []U {
	out := make([]U, len(items))
	for i, it := range items {
		out[i] = f(it)
	}
	return out
}
