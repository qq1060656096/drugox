package biz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/event"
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

// outboxBatch 是查看发件箱的默认页大小，也是补发时每次取出的事件数。
const outboxBatch = 100

// Subscription 是读者对一本书的可借订阅。新订阅由 NoticeRepo.SaveSubscription 建：读者已经在等这本书时
// 不再建，由库里的唯一索引保证，所以没有工厂。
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
	ID                 uint64
	EventID            string // 还书事件 ID，唯一
	BookID             uint64
	LastSubscriptionID uint64 // 还书时在等这本书的订阅里最大的 ID，没人在等时是 0：这个事件只通知到它为止
	CreatedAt          time.Time
	SentAt             *time.Time // 发到队列的时间，没发时为 nil
	Attempts           int        // 发送失败的次数
	LastError          string     // 最后一次发送失败的原因
}

// Available 是一本书从没有可借变成可借的事件，NotifySubscribers 处理它。队列里的消息格式见 service.BookAvailableEvent。
type Available struct {
	// EventID 是事件 ID，通知读者时按 (event_id, reader_id) 去重。
	EventID string
	// BookID 是变成可借的图书。
	BookID uint64
	// LastSubscriptionID 是还书时在等这本书的订阅里最大的 ID：只通知 ID 不超过它的订阅。事件可能很久以后才处理
	// （重试、重放死信），这期间新来的订阅等的是下一次还书，不归这个事件管。
	LastSubscriptionID uint64
}

// BookBecameAvailable 报告还书 ev 是否让这本书从没有可借变成可借（还回之后可借册数是 1），只有这时才提醒。
func BookBecameAvailable(ev event.Return) bool { return ev.Available == 1 }

// NoticeRepo 是可借提醒的存取接口（接口定义在使用方），data 包实现它：收业务对象、返回业务对象。方法名照 Kratos 的仓储：Save、List 加实体名，
// 发件箱的状态用 MarkOutboxSent、MarkOutboxFailed。
type NoticeRepo interface {
	// SaveSubscription 保存读者 s.ReaderID 对图书 s.BookID 的订阅。读者已经在等这本书时返回原来的订阅，created 为 false；
	// 读者、图书不存在时返回 ErrReaderNotFound、ErrBookNotFound。
	SaveSubscription(ctx context.Context, s *Subscription) (sub *Subscription, created bool, err error)
	// ListSubscriptions 返回订阅，bookID 不为 0 时只返回这本书的，按 ID 排序。
	ListSubscriptions(ctx context.Context, bookID uint64) ([]*Subscription, error)
	// ListWaitingSubscriptions 返回在等图书 bookID、ID 不超过 lastID 的订阅，按 ID 排序。
	ListWaitingSubscriptions(ctx context.Context, bookID, lastID uint64) ([]*Subscription, error)
	// SaveNotification 在一个事务里记下发给订阅 sub 的通知，并把订阅标成已通知。
	// 这位读者已经有事件 eventID 的通知时（重复投递、重放）不再记，sent 为 false。
	SaveNotification(ctx context.Context, sub *Subscription, eventID string) (sent bool, err error)
	// RecordSubscriptionFailure 记下发给订阅 id 失败一次和原因，订阅仍然在等。
	RecordSubscriptionFailure(ctx context.Context, id uint64, cause error) error
	// ListNotifications 返回通知，readerID 不为 0 时只返回这位读者的，按 ID 排序。
	ListNotifications(ctx context.Context, readerID uint64) ([]*Notification, error)
	// AddOutbox 在还书的事务里把还书事件 ev 写进发件箱，和还书一起提交或回滚（见 event.Hook）。同一个事件只写一次。
	// 同时记下这时在等这本书的订阅里最大的 ID（OutboxEntry.LastSubscriptionID）。
	AddOutbox(ctx context.Context, ev event.Return) error
	// ReserveOutbox 写入事件，能在插入时领取就返回本次事件及其租约。没有领取时返回空事件和零租约。
	ReserveOutbox(ctx context.Context, ev event.Return) (*OutboxEntry, int64, error)
	// ListOutbox 返回一页事件和符合条件的总数。
	ListOutbox(ctx context.Context, all bool, offset, limit int) ([]*OutboxEntry, int64, error)
	// OutboxStatus 汇总未发送的事件，包含已领取但还没有确认发送的事件。
	OutboxStatus(ctx context.Context) (*OutboxStatus, error)
	// PendingReturn 只查本次还书的待发事件，已经发出或不存在时返回 nil。
	PendingReturn(ctx context.Context, loanID uint64) (*OutboxEntry, error)
	// LastPendingID 返回当前待发事件最大的 ID，没有时返回 0。
	LastPendingID(ctx context.Context) (uint64, error)
	// RelayBatch 按 ID 升序列出 (after, through] 范围内的待发事件。
	RelayBatch(ctx context.Context, after, through uint64, limit int) ([]*OutboxEntry, error)
	// ClaimOutbox 仅在还没发出且无人持有有效租约时领取，返回租约到期时间（Unix 毫秒），没领到返回 0。
	ClaimOutbox(ctx context.Context, id uint64) (int64, error)
	// MarkOutboxSent 和 MarkOutboxFailed 只更新本次领取的事件，避免覆盖接手补发的进程写入的结果。
	MarkOutboxSent(ctx context.Context, id uint64, lease int64) error
	MarkOutboxFailed(ctx context.Context, id uint64, lease int64, cause error) error
}

// CreateSubscriptionParams 是 CreateSubscription 的参数：哪位读者订阅哪本书。
// json 标签名是校验错误里的字段名，和 HTTP 请求体的字段名一致。
type CreateSubscriptionParams struct {
	// ReaderID 是读者 ID，必填。
	ReaderID uint64 `json:"reader_id" validate:"required"`
	// BookID 是图书 ID，必填。
	BookID uint64 `json:"book_id" validate:"required"`
}

// ListOutboxParams 是 ListOutbox 的参数：要发件箱里的哪些事件。
type ListOutboxParams struct {
	// All 为 true 时要最近的事件，已经发出的也算（SentAt 是发出的时间）；为 false 时只要还没发出的。
	All  bool `json:"all"`
	Page int  `json:"page" validate:"omitempty,min=1,max=1000000"`
	Size int  `json:"size" validate:"omitempty,min=1,max=100"`
}

// OutboxPage 是一页发件箱事件。
type OutboxPage struct {
	Items      []*OutboxEntry
	Total      int64
	Page, Size int
	HasMore    bool
}

// OutboxStatus 是发件箱积压情况。Failed 只算仍未发出的失败事件。
type OutboxStatus struct {
	Pending         int64
	Failed          int64
	OldestPendingAt *time.Time
}

// Drill 是演练用的发送失败：给 ReaderIDs 里的读者发提醒时模拟失败，消息第 1~Attempts 次处理时失败，之后成功；
// Attempts 为 0 时一直失败。ReaderIDs 为空时不模拟。
type Drill struct {
	// ReaderIDs 是模拟失败的读者 ID。
	ReaderIDs []uint64
	// Attempts 是模拟失败的处理次数。
	Attempts int
}

// NoticeUsecase 是可借提醒的业务规则：订阅（参数在这里校验）、还书时写发件箱、给在等的读者发提醒（去重、补发失败的读者）。
// “已经在等就不再订阅”和通知的去重要对着库里的数据判断，由 NoticeRepo 靠唯一索引完成。
// 方法和 service 里调用它的方法同名：service 收 Input 的，这里收同名的 Params；service 直接收 id 的，这里也直接收 id。
type NoticeUsecase struct {
	repo  NoticeRepo
	drill Drill
	log   *slog.Logger
}

// NewNoticeUsecase 创建 NoticeUsecase：drill 是演练开关，log 记录发出的提醒，为 nil 时用 slog.Default()。
func NewNoticeUsecase(repo NoticeRepo, drill Drill, log *slog.Logger) *NoticeUsecase {
	if log == nil {
		log = slog.Default()
	}
	return &NoticeUsecase{repo: repo, drill: drill, log: log}
}

// CreateSubscription 让读者 p.ReaderID 订阅图书 p.BookID 的可借提醒；已经在等时返回原来的订阅，created 为 false。
// 参数不合法时返回 *mvalid.Error；读者、图书不存在时分别返回 ErrReaderNotFound、ErrBookNotFound。
func (uc *NoticeUsecase) CreateSubscription(ctx context.Context, p CreateSubscriptionParams) (sub *Subscription, created bool, err error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, false, err
	}
	return uc.repo.SaveSubscription(ctx, &Subscription{ReaderID: p.ReaderID, BookID: p.BookID})
}

// ListSubscription 返回订阅，bookID 不为 0 时只返回这本书的。
func (uc *NoticeUsecase) ListSubscription(ctx context.Context, bookID uint64) ([]*Subscription, error) {
	return uc.repo.ListSubscriptions(ctx, bookID)
}

// ListNotification 返回通知，readerID 不为 0 时只返回这位读者的。
func (uc *NoticeUsecase) ListNotification(ctx context.Context, readerID uint64) ([]*Notification, error) {
	return uc.repo.ListNotifications(ctx, readerID)
}

// ListOutbox 默认从最早的待发事件开始。All 时从最新的记录分页，每页内仍按 ID 升序返回。
func (uc *NoticeUsecase) ListOutbox(ctx context.Context, p ListOutboxParams) (*OutboxPage, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	if p.Page == 0 {
		p.Page = 1
	}
	if p.Size == 0 {
		p.Size = outboxBatch
	}
	offset := (p.Page - 1) * p.Size
	entries, total, err := uc.repo.ListOutbox(ctx, p.All, offset, p.Size)
	if err != nil {
		return nil, err
	}
	return &OutboxPage{Items: entries, Total: total, Page: p.Page, Size: p.Size, HasMore: int64(offset+p.Size) < total}, nil
}

// OutboxStatus 查看当前库的待发和失败情况。
func (uc *NoticeUsecase) OutboxStatus(ctx context.Context) (*OutboxStatus, error) {
	return uc.repo.OutboxStatus(ctx)
}

// PendingReturn 查这次还书留下的待发事件。
func (uc *NoticeUsecase) PendingReturn(ctx context.Context, loanID uint64) (*OutboxEntry, error) {
	return uc.repo.PendingReturn(ctx, loanID)
}

// LastPendingID 确定本轮补发的上界，避免持续还书时任务一直不退出。
func (uc *NoticeUsecase) LastPendingID(ctx context.Context) (uint64, error) {
	return uc.repo.LastPendingID(ctx)
}

// RelayBatch 返回下一批待补发的事件。
func (uc *NoticeUsecase) RelayBatch(ctx context.Context, after, through uint64) ([]*OutboxEntry, error) {
	return uc.repo.RelayBatch(ctx, after, through, outboxBatch)
}

// ClaimOutbox 尝试领取一条待发事件。
func (uc *NoticeUsecase) ClaimOutbox(ctx context.Context, id uint64) (int64, error) {
	return uc.repo.ClaimOutbox(ctx, id)
}

// MarkOutboxSent 把本次领取的事件标成已发送。
func (uc *NoticeUsecase) MarkOutboxSent(ctx context.Context, id uint64, lease int64) error {
	return uc.repo.MarkOutboxSent(ctx, id, lease)
}

// MarkOutboxFailed 记下本次发送失败的原因，归还事件供下次补发。
func (uc *NoticeUsecase) MarkOutboxFailed(ctx context.Context, id uint64, lease int64, cause error) error {
	return uc.repo.MarkOutboxFailed(ctx, id, lease, cause)
}

// RecordReturn 在还书的事务里处理还书 ev：书从没有可借变成可借时（BookBecameAvailable）把还书事件写进发件箱，
// 和还书一起提交或回滚；其他时候什么都不做。
func (uc *NoticeUsecase) RecordReturn(ctx context.Context, ev event.Return) error {
	if !BookBecameAvailable(ev) {
		return nil
	}
	return uc.repo.AddOutbox(ctx, ev)
}

// ReserveReturn 只在图书变成可借时写入发件箱，并尝试随还书事务一并领取。
func (uc *NoticeUsecase) ReserveReturn(ctx context.Context, ev event.Return) (*OutboxEntry, int64, error) {
	if !BookBecameAvailable(ev) {
		return nil, 0, nil
	}
	return uc.repo.ReserveOutbox(ctx, ev)
}

// SaveNotification 记录通知并结束订阅，返回是否首次通知。
func (uc *NoticeUsecase) SaveNotification(ctx context.Context, sub *Subscription, eventID string) (bool, error) {
	return uc.repo.SaveNotification(ctx, sub, eventID)
}

// NotifySubscribers 处理可借事件 av：给还书时在等这本书的每位读者发提醒（模拟：记一条通知、写一行日志）。attempt 是
// 这条消息第几次处理。已经通知过的读者跳过；有读者发送失败时记下原因、返回错误，重试和重放死信时只补发失败的读者。
// 还书之后才来的订阅（ID 比 av.LastSubscriptionID 大）不通知：它们等的是下一次还书，旧事件重放时不能把它们结束掉。
// save 由 service 提供，每位读者的通知单独提交。
func (uc *NoticeUsecase) NotifySubscribers(ctx context.Context, av *Available, attempt int, save func(context.Context, *Subscription, string) (bool, error)) error {
	subs, err := uc.repo.ListWaitingSubscriptions(ctx, av.BookID, av.LastSubscriptionID)
	if err != nil {
		return err
	}
	var failed []uint64
	for _, sub := range subs {
		if uc.simulateFailure(sub.ReaderID, attempt) {
			cause := fmt.Errorf("simulated failure for reader %d on attempt %d (notice.fail_reader_ids)", sub.ReaderID, attempt)
			if err := uc.repo.RecordSubscriptionFailure(ctx, sub.ID, cause); err != nil {
				return err
			}
			failed = append(failed, sub.ReaderID)
			continue
		}
		sent, err := save(ctx, sub, av.EventID)
		if err != nil {
			return err
		}
		if sent {
			uc.log.InfoContext(ctx, "book available notice sent (simulated)", "event_id", av.EventID, "book_id", av.BookID, "reader_id", sub.ReaderID)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("notice: %s: failed to notify readers %v of %d", av.EventID, failed, len(subs))
	}
	return nil
}

// simulateFailure 报告按演练开关给读者 readerID 发提醒时是否模拟失败。
func (uc *NoticeUsecase) simulateFailure(readerID uint64, attempt int) bool {
	return slices.Contains(uc.drill.ReaderIDs, readerID) && (uc.drill.Attempts == 0 || attempt <= uc.drill.Attempts)
}
