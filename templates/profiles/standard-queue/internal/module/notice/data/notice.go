package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

const outboxLease = time.Minute

type outboxRecord struct {
	LeaseUntilMS       int64 `gorm:"column:lease_until_ms"`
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
	return &biz.OutboxEntry{
		ID: rec.ID, EventID: rec.EventID, BookID: rec.BookID, LastSubscriptionID: rec.LastSubscriptionID,
		CreatedAt: rec.CreatedAt.UTC(), SentAt: utc(rec.SentAt), Attempts: rec.Attempts, LastError: rec.LastError,
	}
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
	_, _, err := r.insertOutbox(ctx, ev, false)
	return err
}

// ReserveOutbox 在 SQLite 插入新事件时直接写入租约，提交后不必重新读事件和争用写锁。
// 其他数据库沿用提交后按唯一索引查询、条件更新的方式，不依赖驱动返回自增 ID 或冲突行数的差异。
func (r *noticeRepo) ReserveOutbox(ctx context.Context, ev event.Return) (*biz.OutboxEntry, int64, error) {
	return r.insertOutbox(ctx, ev, true)
}

func (r *noticeRepo) insertOutbox(ctx context.Context, ev event.Return, reserve bool) (*biz.OutboxEntry, int64, error) {
	tx, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, 0, err
	}
	var last uint64
	err = tx.Model(&subscriptionRecord{}).Where("book_id = ? AND status = ?", ev.BookID, biz.StatusWaiting).
		Select("COALESCE(MAX(id), 0)").Scan(&last).Error
	if err != nil {
		return nil, 0, fmt.Errorf("notice: add to outbox: %w", err)
	}
	rec := outboxRecord{EventID: EventID(ev.LoanID), BookID: ev.BookID, LastSubscriptionID: last, CreatedAt: now()}
	if reserve && tx.Name() == "sqlite" {
		rec.LeaseUntilMS = rec.CreatedAt.Add(outboxLease).UnixMilli()
	}
	res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_id"}}, DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return nil, 0, fmt.Errorf("notice: add to outbox: %w", res.Error)
	}
	// 已有事件的租约属于原来的发送者。冲突时不能拿当前内存里的值当作领取凭据。
	if res.RowsAffected == 0 || rec.LeaseUntilMS == 0 {
		return nil, 0, nil
	}
	if rec.ID == 0 {
		return nil, 0, fmt.Errorf("notice: missing id for reserved outbox event %s", rec.EventID)
	}
	return rec.toBiz(), rec.LeaseUntilMS, nil
}

// EventID 返回借阅记录 loanID 的还书事件 ID。
func EventID(loanID uint64) string { return "return:" + strconv.FormatUint(loanID, 10) }

// ListOutbox 默认按待发顺序分页。查全部时从最近的事件开始分，页内仍按正序展示。
func (r *noticeRepo) ListOutbox(ctx context.Context, all bool, offset, limit int) ([]*biz.OutboxEntry, int64, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, 0, err
	}
	q := db.Model(&outboxRecord{})
	order := "id"
	if all {
		order = "id DESC"
	} else {
		q = q.Where("sent_at IS NULL")
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	entries, err := readOutbox(q.Order(order).Offset(offset).Limit(limit))
	if err != nil {
		return nil, 0, err
	}
	if all {
		slices.Reverse(entries)
	}
	return entries, total, nil
}

// OutboxStatus 汇总当前库待发、失败的事件数，另取最早的时间以保留各数据库的时间类型。
func (r *noticeRepo) OutboxStatus(ctx context.Context) (*biz.OutboxStatus, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	var counts struct{ Pending, Failed int64 }
	err = db.Model(&outboxRecord{}).Where("sent_at IS NULL").
		Select("COUNT(*) AS pending, COUNT(CASE WHEN attempts > 0 THEN 1 END) AS failed").Scan(&counts).Error
	if err != nil {
		return nil, err
	}
	out := &biz.OutboxStatus{Pending: counts.Pending, Failed: counts.Failed}
	if out.Pending > 0 {
		var oldest outboxRecord
		res := db.Select("created_at").Where("sent_at IS NULL").Order("created_at").Limit(1).Find(&oldest)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected != 0 {
			out.OldestPendingAt = utc(&oldest.CreatedAt)
		}
	}
	return out, nil
}

// PendingReturn 按还书事件的唯一索引查找，提交回调无需扫描其他请求的事件。
func (r *noticeRepo) PendingReturn(ctx context.Context, loanID uint64) (*biz.OutboxEntry, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	var rec outboxRecord
	res := db.Where("event_id = ? AND sent_at IS NULL", EventID(loanID)).Limit(1).Find(&rec)
	if res.Error != nil || res.RowsAffected == 0 {
		return nil, res.Error
	}
	return rec.toBiz(), nil
}

// LastPendingID 返回待发事件最大的 ID。
func (r *noticeRepo) LastPendingID(ctx context.Context) (uint64, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return 0, err
	}
	var id uint64
	err = db.Model(&outboxRecord{}).Where("sent_at IS NULL").Select("COALESCE(MAX(id), 0)").Scan(&id).Error
	return id, err
}

// RelayBatch 用 ID 翻页，前一批发出后待发集合缩小也不会跳过记录。
func (r *noticeRepo) RelayBatch(ctx context.Context, after, through uint64, limit int) ([]*biz.OutboxEntry, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	return readOutbox(db.Where("sent_at IS NULL AND id > ? AND id <= ? AND lease_until_ms <= ?", after, through, now().UnixMilli()).Order("id").Limit(limit))
}

func readOutbox(q *gorm.DB) ([]*biz.OutboxEntry, error) {
	var recs []outboxRecord
	if err := q.Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("notice: list outbox: %w", err)
	}
	out := make([]*biz.OutboxEntry, len(recs))
	for i, rec := range recs {
		out[i] = rec.toBiz()
	}
	return out, nil
}

// ClaimOutbox 一条条件更新领取事件，不在发消息时持有数据库事务。租约过期后可以重新领取，
// 新的到期时间一定大于旧值，完成时用它辨别是否还是原来的发送者。
func (r *noticeRepo) ClaimOutbox(ctx context.Context, id uint64) (int64, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return 0, err
	}
	at := now()
	lease := at.Add(outboxLease).UnixMilli()
	res := db.Model(&outboxRecord{}).Where("id = ? AND sent_at IS NULL AND lease_until_ms <= ?", id, at.UnixMilli()).
		Update("lease_until_ms", lease)
	if res.Error != nil || res.RowsAffected == 0 {
		return 0, res.Error
	}
	return lease, nil
}

// MarkOutboxSent 确认发送并释放租约。
func (r *noticeRepo) MarkOutboxSent(ctx context.Context, id uint64, lease int64) error {
	return r.finishOutbox(ctx, id, lease, map[string]any{"sent_at": now()})
}

// MarkOutboxFailed 记下发送失败的原因，允许立即重试。
func (r *noticeRepo) MarkOutboxFailed(ctx context.Context, id uint64, lease int64, cause error) error {
	return r.finishOutbox(ctx, id, lease, map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": truncate(cause.Error())})
}

func (r *noticeRepo) finishOutbox(ctx context.Context, id uint64, lease int64, values map[string]any) error {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	values["lease_until_ms"] = 0
	res := db.Model(&outboxRecord{}).Where("id = ? AND sent_at IS NULL AND lease_until_ms = ? AND lease_until_ms > 0", id, lease).Updates(values)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("notice: lost lease for outbox entry %d", id)
	}
	return nil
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
