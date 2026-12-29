package data

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/stock"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/biz"
)

// maxErrorLen 是保存的失败原因的最大长度（字节）。
const maxErrorLen = 500

type subscriptionRecord struct {
	ID       uint64
	ReaderID uint64
	BookID   uint64
	Status   string
	// ClosedID 在等时是 0，通知后是订阅自己的 ID。唯一索引 (reader_id, book_id, closed_id) 让每位读者对一本书
	// 最多有一条在等的订阅，已通知的不限。只在 data 里用，不给 biz。
	ClosedID   uint64
	Attempts   int
	LastError  string
	CreatedAt  time.Time
	NotifiedAt *time.Time
}

// TableName 返回表名 subscriptions。
func (subscriptionRecord) TableName() string { return "subscriptions" }

// toBiz 把 subscriptionRecord 转成 biz.Subscription。有的驱动按本地时区返回时间，这里和下面的转换都换成 UTC。
func (rec subscriptionRecord) toBiz() *biz.Subscription {
	return &biz.Subscription{
		ID: rec.ID, ReaderID: rec.ReaderID, BookID: rec.BookID, Status: rec.Status,
		Attempts: rec.Attempts, LastError: rec.LastError, CreatedAt: rec.CreatedAt.UTC(), NotifiedAt: utc(rec.NotifiedAt),
	}
}

type notificationRecord struct {
	ID             uint64
	EventID        string
	SubscriptionID uint64
	ReaderID       uint64
	BookID         uint64
	CreatedAt      time.Time
}

// TableName 返回表名 notifications。
func (notificationRecord) TableName() string { return "notifications" }

func (rec notificationRecord) toBiz() *biz.Notification {
	n := biz.Notification(rec)
	n.CreatedAt = rec.CreatedAt.UTC()
	return &n
}

type outboxRecord struct {
	ID                 uint64
	EventID            string
	BookID             uint64
	LastSubscriptionID uint64
	CreatedAt          time.Time
	SentAt             *time.Time
	Attempts           int
	LastError          string
}

// TableName 返回表名 notice_outbox。
func (outboxRecord) TableName() string { return "notice_outbox" }

func (rec outboxRecord) toBiz() *biz.OutboxEntry {
	e := biz.OutboxEntry(rec)
	e.CreatedAt, e.SentAt = rec.CreatedAt.UTC(), utc(rec.SentAt)
	return &e
}

// noticeRepo 是 biz.NoticeRepo 的实现。
type noticeRepo struct {
}

// NewNoticeRepo 返回在当前默认库上读写可借提醒的 biz.NoticeRepo。
func NewNoticeRepo() biz.NoticeRepo { return &noticeRepo{} }

// SaveSubscription 让读者订阅一本书的可借提醒。读者已经在等这本书时返回原来的订阅，created 为 false。
// 不先查再插：直接插入，已经有在等的订阅时被唯一索引 uk_subscriptions_waiting 挡住（什么都不做），
// 所以同一位读者同时提交几次也只有一条。
func (r *noticeRepo) SaveSubscription(ctx context.Context, s *biz.Subscription) (*biz.Subscription, bool, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, false, err
	}
	readerID, bookID := s.ReaderID, s.BookID
	if ok, err := lending.ReaderExists(ctx, readerID); err != nil {
		return nil, false, fmt.Errorf("notice: subscribe: %w", err)
	} else if !ok {
		return nil, false, biz.ErrReaderNotFound
	}
	if _, err := stock.Available(ctx, bookID); errors.Is(err, stock.ErrNotFound) {
		return nil, false, biz.ErrBookNotFound
	} else if err != nil {
		return nil, false, fmt.Errorf("notice: subscribe: %w", err)
	}
	rec := subscriptionRecord{ReaderID: readerID, BookID: bookID, Status: biz.StatusWaiting, CreatedAt: now()}
	res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "reader_id"}, {Name: "book_id"}, {Name: "closed_id"}}, DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return nil, false, fmt.Errorf("notice: subscribe: %w", res.Error)
	}
	q := db.Where("reader_id = ? AND book_id = ? AND closed_id = 0", readerID, bookID)
	if db.Name() == "mysql" {
		// 前面查询读者时可能已经建立了快照。用当前读才能看到并发请求刚提交的同一条订阅。
		q = q.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var waiting subscriptionRecord
	if err := q.First(&waiting).Error; err != nil {
		return nil, false, fmt.Errorf("notice: subscribe: %w", err)
	}
	return waiting.toBiz(), res.RowsAffected > 0, nil
}

// ListSubscriptions 返回订阅，bookID 不为 0 时只返回这本书的，按 ID 排序。
func (r *noticeRepo) ListSubscriptions(ctx context.Context, bookID uint64) ([]*biz.Subscription, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	q := db.Order("id")
	if bookID != 0 {
		q = q.Where("book_id = ?", bookID)
	}
	var recs []subscriptionRecord
	if err := q.Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("notice: list subscriptions: %w", err)
	}
	out := make([]*biz.Subscription, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// ListWaitingSubscriptions 返回在等图书 bookID、ID 不超过 lastID 的订阅，按 ID 排序。
func (r *noticeRepo) ListWaitingSubscriptions(ctx context.Context, bookID, lastID uint64) ([]*biz.Subscription, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	var recs []subscriptionRecord
	err = db.Where("book_id = ? AND status = ? AND id <= ?", bookID, biz.StatusWaiting, lastID).Order("id").Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("notice: list waiting subscriptions: %w", err)
	}
	out := make([]*biz.Subscription, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// SaveNotification 在一个事务里记下发给订阅 sub 的通知，并把订阅标成已通知（closed_id 改成自己的 ID，
// 读者可以再订阅这本书）。
// 这位读者已经有这个事件的通知时（重复投递、重放）不再记，sent 为 false。
func (r *noticeRepo) SaveNotification(ctx context.Context, sub *biz.Subscription, eventID string) (bool, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return false, err
	}
	t := now()
	rec := notificationRecord{EventID: eventID, SubscriptionID: sub.ID, ReaderID: sub.ReaderID, BookID: sub.BookID, CreatedAt: t}
	res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_id"}, {Name: "reader_id"}}, DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return false, fmt.Errorf("notice: notify reader %d: %w", sub.ReaderID, res.Error)
	}
	err = db.Model(&subscriptionRecord{}).Where("id = ? AND status = ?", sub.ID, biz.StatusWaiting).
		Updates(map[string]any{"status": biz.StatusNotified, "notified_at": t, "closed_id": gorm.Expr("id")}).Error
	if err != nil {
		return false, fmt.Errorf("notice: notify reader %d: %w", sub.ReaderID, err)
	}
	return res.RowsAffected > 0, nil
}

// RecordSubscriptionFailure 记下发给订阅 id 失败一次和原因，订阅仍然在等，下次处理时补发。
func (r *noticeRepo) RecordSubscriptionFailure(ctx context.Context, id uint64, cause error) error {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	return db.Model(&subscriptionRecord{}).Where("id = ?", id).
		Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": truncate(cause.Error())}).Error
}

// ListNotifications 返回通知，readerID 不为 0 时只返回这位读者的，按 ID 排序。
func (r *noticeRepo) ListNotifications(ctx context.Context, readerID uint64) ([]*biz.Notification, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	q := db.Order("id")
	if readerID != 0 {
		q = q.Where("reader_id = ?", readerID)
	}
	var recs []notificationRecord
	if err := q.Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("notice: list notifications: %w", err)
	}
	out := make([]*biz.Notification, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// AddOutbox 在还书的事务里把还书事件写进发件箱，和还书一起提交或回滚。同一个事件只写一次。
// 同时记下这时在等这本书的订阅里最大的 ID：事件只通知到它为止，之后才来的订阅等下一次还书。
func (r *noticeRepo) AddOutbox(ctx context.Context, ev event.Return) error {
	tx, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	var last uint64
	err = tx.Model(&subscriptionRecord{}).Where("book_id = ? AND status = ?", ev.BookID, biz.StatusWaiting).
		Select("COALESCE(MAX(id), 0)").Scan(&last).Error
	if err != nil {
		return fmt.Errorf("notice: add to outbox: %w", err)
	}
	rec := outboxRecord{EventID: EventID(ev.LoanID), BookID: ev.BookID, LastSubscriptionID: last, CreatedAt: now()}
	err = tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_id"}}, DoNothing: true}).Create(&rec).Error
	if err != nil {
		return fmt.Errorf("notice: add to outbox: %w", err)
	}
	return nil
}

// EventID 返回借阅记录 loanID 的还书事件 ID。
func EventID(loanID uint64) string { return "return:" + strconv.FormatUint(loanID, 10) }

// ListPendingOutbox 返回发件箱里还没发到队列的事件，按 ID 排序，最多 limit 条。
func (r *noticeRepo) ListPendingOutbox(ctx context.Context, limit int) ([]*biz.OutboxEntry, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	var recs []outboxRecord
	err = db.Where("sent_at IS NULL").Order("id").Limit(limit).Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("notice: list outbox: %w", err)
	}
	out := make([]*biz.OutboxEntry, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// ListRecentOutbox 返回发件箱里最近的 limit 条事件，已经发出的也算，按 ID 排序。
func (r *noticeRepo) ListRecentOutbox(ctx context.Context, limit int) ([]*biz.OutboxEntry, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	var recs []outboxRecord
	err = db.Order("id DESC").Limit(limit).Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("notice: list outbox: %w", err)
	}
	out := make([]*biz.OutboxEntry, len(recs))
	for i, rec := range recs {
		out[len(recs)-1-i] = rec.toBiz() // 倒序取出最近的，再按 ID 正序返回
	}
	return out, nil
}

// MarkOutboxSent 把发件箱里的事件 id 标成已发送。
func (r *noticeRepo) MarkOutboxSent(ctx context.Context, id uint64) error {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	return db.Model(&outboxRecord{}).Where("id = ?", id).Update("sent_at", now()).Error
}

// MarkOutboxFailed 记下发件箱里的事件 id 发送失败一次和原因。
func (r *noticeRepo) MarkOutboxFailed(ctx context.Context, id uint64, cause error) error {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	return db.Model(&outboxRecord{}).Where("id = ?", id).
		Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": truncate(cause.Error())}).Error
}

// truncate 把失败原因截到 maxErrorLen 字节以内，不截断 UTF-8 字符。
func truncate(s string) string {
	if len(s) <= maxErrorLen {
		return s
	}
	n := maxErrorLen
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
