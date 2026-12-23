package data

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/stock"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/biz"
)

// maxErrorLen 是保存的失败原因的最大长度（字节）。
const maxErrorLen = 500

type subscriptionRecord struct {
	ID         uint64
	ReaderID   uint64
	BookID     uint64
	Status     string
	Attempts   int
	LastError  string
	CreatedAt  time.Time
	NotifiedAt *time.Time
}

func (subscriptionRecord) TableName() string { return "subscriptions" }

func (rec subscriptionRecord) toBiz() *biz.Subscription {
	sub := biz.Subscription(rec)
	return &sub
}

type notificationRecord struct {
	ID             uint64
	EventID        string
	SubscriptionID uint64
	ReaderID       uint64
	BookID         uint64
	CreatedAt      time.Time
}

func (notificationRecord) TableName() string { return "notifications" }

func (rec notificationRecord) toBiz() *biz.Notification {
	n := biz.Notification(rec)
	return &n
}

type outboxRecord struct {
	ID        uint64
	EventID   string
	BookID    uint64
	CreatedAt time.Time
	SentAt    *time.Time
	Attempts  int
	LastError string
}

func (outboxRecord) TableName() string { return "notice_outbox" }

func (rec outboxRecord) toBiz() *biz.OutboxEntry {
	e := biz.OutboxEntry(rec)
	return &e
}

// noticeRepo 是 biz.NoticeRepo 的实现。
type noticeRepo struct {
	data *Data
}

// NewNoticeRepo 返回在 data 的业务库上读写可借提醒的 biz.NoticeRepo。
func NewNoticeRepo(data *Data) biz.NoticeRepo { return &noticeRepo{data: data} }

// SaveSubscription 让读者订阅一本书的可借提醒。读者已经在等这本书时返回原来的订阅，created 为 false。
func (r *noticeRepo) SaveSubscription(ctx context.Context, s *biz.Subscription) (sub *biz.Subscription, created bool, err error) {
	readerID, bookID := s.ReaderID, s.BookID
	err = r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
		if ok, err := event.ReaderExists(tx, readerID); err != nil {
			return err
		} else if !ok {
			return biz.ErrReaderNotFound
		}
		if _, err := stock.Available(tx, bookID); errors.Is(err, stock.ErrNotFound) {
			return biz.ErrBookNotFound
		} else if err != nil {
			return err
		}
		var rec subscriptionRecord
		err := tx.Where("reader_id = ? AND book_id = ? AND status = ?", readerID, bookID, biz.StatusWaiting).First(&rec).Error
		if err == nil {
			sub = rec.toBiz()
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		rec = subscriptionRecord{ReaderID: readerID, BookID: bookID, Status: biz.StatusWaiting, CreatedAt: now()}
		if err := tx.Create(&rec).Error; err != nil {
			return err
		}
		sub, created = rec.toBiz(), true
		return nil
	})
	if err != nil {
		if !errors.Is(err, biz.ErrReaderNotFound) && !errors.Is(err, biz.ErrBookNotFound) {
			err = fmt.Errorf("notice: subscribe: %w", err)
		}
		return nil, false, err
	}
	return sub, created, nil
}

// ListSubscriptions 返回订阅，bookID 不为 0 时只返回这本书的，按 ID 排序。
func (r *noticeRepo) ListSubscriptions(ctx context.Context, bookID uint64) ([]*biz.Subscription, error) {
	var recs []subscriptionRecord
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		q := tx.Order("id")
		if bookID != 0 {
			q = q.Where("book_id = ?", bookID)
		}
		return q.Find(&recs).Error
	})
	if err != nil {
		return nil, fmt.Errorf("notice: list subscriptions: %w", err)
	}
	out := make([]*biz.Subscription, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// ListWaitingSubscriptions 返回在等图书 bookID 的订阅，按 ID 排序。
func (r *noticeRepo) ListWaitingSubscriptions(ctx context.Context, bookID uint64) ([]*biz.Subscription, error) {
	var recs []subscriptionRecord
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Where("book_id = ? AND status = ?", bookID, biz.StatusWaiting).Order("id").Find(&recs).Error
	})
	if err != nil {
		return nil, fmt.Errorf("notice: list waiting subscriptions: %w", err)
	}
	out := make([]*biz.Subscription, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// SaveNotification 在一个事务里记下发给订阅 sub 的通知，并把订阅标成已通知。
// 这位读者已经有这个事件的通知时（重复投递、重放）不再记，sent 为 false。
func (r *noticeRepo) SaveNotification(ctx context.Context, sub *biz.Subscription, eventID string) (sent bool, err error) {
	err = r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
		t := now()
		rec := notificationRecord{EventID: eventID, SubscriptionID: sub.ID, ReaderID: sub.ReaderID, BookID: sub.BookID, CreatedAt: t}
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_id"}, {Name: "reader_id"}}, DoNothing: true}).Create(&rec)
		if res.Error != nil {
			return res.Error
		}
		sent = res.RowsAffected > 0
		return tx.Model(&subscriptionRecord{}).Where("id = ? AND status = ?", sub.ID, biz.StatusWaiting).
			Updates(map[string]any{"status": biz.StatusNotified, "notified_at": t}).Error
	})
	if err != nil {
		return false, fmt.Errorf("notice: notify reader %d: %w", sub.ReaderID, err)
	}
	return sent, nil
}

// RecordSubscriptionFailure 记下发给订阅 id 失败一次和原因，订阅仍然在等，下次处理时补发。
func (r *noticeRepo) RecordSubscriptionFailure(ctx context.Context, id uint64, cause error) error {
	return r.data.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Model(&subscriptionRecord{}).Where("id = ?", id).
			Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": truncate(cause.Error())}).Error
	})
}

// ListNotifications 返回通知，readerID 不为 0 时只返回这位读者的，按 ID 排序。
func (r *noticeRepo) ListNotifications(ctx context.Context, readerID uint64) ([]*biz.Notification, error) {
	var recs []notificationRecord
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		q := tx.Order("id")
		if readerID != 0 {
			q = q.Where("reader_id = ?", readerID)
		}
		return q.Find(&recs).Error
	})
	if err != nil {
		return nil, fmt.Errorf("notice: list notifications: %w", err)
	}
	out := make([]*biz.Notification, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// AddOutbox 在还书的事务 tx 里把还书事件写进发件箱，和还书一起提交或回滚。同一个事件只写一次。
func (r *noticeRepo) AddOutbox(tx *gorm.DB, ev event.Return) error {
	rec := outboxRecord{EventID: EventID(ev.LoanID), BookID: ev.BookID, CreatedAt: now()}
	err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_id"}}, DoNothing: true}).Create(&rec).Error
	if err != nil {
		return fmt.Errorf("notice: add to outbox: %w", err)
	}
	return nil
}

// EventID 返回借阅记录 loanID 的还书事件 ID。
func EventID(loanID uint64) string { return "return:" + strconv.FormatUint(loanID, 10) }

// ListPendingOutbox 返回发件箱里还没发到队列的事件，按 ID 排序，最多 limit 条。
func (r *noticeRepo) ListPendingOutbox(ctx context.Context, limit int) ([]*biz.OutboxEntry, error) {
	var recs []outboxRecord
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Where("sent_at IS NULL").Order("id").Limit(limit).Find(&recs).Error
	})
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
	var recs []outboxRecord
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Order("id DESC").Limit(limit).Find(&recs).Error
	})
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
	return r.data.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Model(&outboxRecord{}).Where("id = ?", id).Update("sent_at", now()).Error
	})
}

// MarkOutboxFailed 记下发件箱里的事件 id 发送失败一次和原因。
func (r *noticeRepo) MarkOutboxFailed(ctx context.Context, id uint64, cause error) error {
	return r.data.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Model(&outboxRecord{}).Where("id = ?", id).
			Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": truncate(cause.Error())}).Error
	})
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
