package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
)

// record 是表 verification_code 的一行。不直接用 biz.Code：表结构和业务对象可以各自变化。
type record struct {
	ID          uint64 `gorm:"column:verification_code_id;primaryKey"`
	ContactType int8
	Contact     string
	Purpose     int8
	CodeHash    string
	FailCount   int
	ExpiresAt   time.Time
	UsedAt      *time.Time
	CreatedAt   time.Time // biz.NewCode 填好了，不是零值时 gorm 不会再自动设置
}

// TableName 返回表名 verification_code，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "verification_code" }

// contactRecord 是表 verification_contact 的一行：一个号最近一次是什么时候发的。只有 Save 用它，不对应业务对象。
type contactRecord struct {
	ID      uint64 `gorm:"column:verification_contact_id;primaryKey"`
	Contact string
	SentAt  time.Time
}

// TableName 返回表名 verification_contact。
func (contactRecord) TableName() string { return "verification_contact" }

// toBiz 把 record 转成 biz.Code。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.Code {
	c := &biz.Code{
		ID:          rec.ID,
		ContactType: rec.ContactType,
		Contact:     rec.Contact,
		Purpose:     rec.Purpose,
		CodeHash:    rec.CodeHash,
		FailCount:   rec.FailCount,
		ExpiresAt:   rec.ExpiresAt.UTC(),
		CreatedAt:   rec.CreatedAt.UTC(),
	}
	if rec.UsedAt != nil {
		at := rec.UsedAt.UTC()
		c.UsedAt = &at
	}
	return c
}

// toRecord 把 biz.Code 转成 record。
func toRecord(c *biz.Code) record {
	return record{
		ID:          c.ID,
		ContactType: c.ContactType,
		Contact:     c.Contact,
		Purpose:     c.Purpose,
		CodeHash:    c.CodeHash,
		FailCount:   c.FailCount,
		ExpiresAt:   c.ExpiresAt,
		UsedAt:      c.UsedAt,
		CreatedAt:   c.CreatedAt,
	}
}

// codeRepo 是 biz.CodeRepo 的实现：用 gorm 读写表 verification_code、verification_contact（表结构见 migrations/default 里模块是 verification 的迁移）。
// 错误的文字里不带手机号：它不会跟着错误进日志。
type codeRepo struct{}

// NewCodeRepo 返回在公共库上存取的 biz.CodeRepo。
func NewCodeRepo() biz.CodeRepo {
	return &codeRepo{}
}

// Save 在一个事务里先占住这个号，再插入验证码 c，返回填上 ID 的整条记录，不修改 c。
// 离上一条不到 interval 时占不到，返回 biz.ErrTooFrequent；插入失败时事务回滚，占的也退回去。
func (r *codeRepo) Save(ctx context.Context, c *biz.Code, interval time.Duration) (*biz.Code, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	rec := toRecord(c)
	ok, err := occupy(db, c.Contact, c.CreatedAt, interval)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, biz.ErrTooFrequent
	}
	if err := db.Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("verification: create code: %w", err)
	}
	return rec.toBiz(), nil
}

// occupy 在事务 db 里把号 contact 最近一次发验证码的时间改成 now，返回改没改成：离上一次不到 interval 时不改，返回 false。
//
// 没发过的号插入一行；已经有了就用一条带条件的 UPDATE 改。同时来的几个请求在这一行上排队，等前一个事务结束，
// 那时时间已经改过，条件不成立，所以只有一个改得到。
//
// 先插入，不先 UPDATE：MySQL 上 UPDATE 不存在的行会锁住那一段空隙，几个事务都锁了再各自插入就会死锁。
func occupy(db *gorm.DB, contact string, now time.Time, interval time.Duration) (bool, error) {
	res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "contact"}}, DoNothing: true}).
		Create(&contactRecord{Contact: contact, SentAt: now})
	if res.Error != nil {
		return false, fmt.Errorf("verification: create contact: %w", res.Error)
	}
	if res.RowsAffected > 0 {
		return true, nil
	}
	res = db.Exec("UPDATE verification_contact SET sent_at = ? WHERE contact = ? AND sent_at <= ?", now, contact, now.Add(-interval))
	if res.Error != nil {
		return false, fmt.Errorf("verification: update contact: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

// FindLatestByPurpose 返回号 contact、用途 purpose 最新的一条（ID 最大的）；一条都没有返回 biz.ErrNotFound。
func (r *codeRepo) FindLatestByPurpose(ctx context.Context, contact string, purpose int8) (*biz.Code, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var rec record
	err = db.Where("contact = ? AND purpose = ?", contact, purpose).
		Order("verification_code_id DESC").Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("verification: find latest code: %w", err)
	}
	return rec.toBiz(), nil
}

// TakeAttempt 用一条带条件的 UPDATE 把验证码 id 的 fail_count 加一：没用掉、fail_count 小于 maxFails 才改。
// 同时来的几条 UPDATE 在这一行上排队，后面的按前面改过的值判断，所以 fail_count 不会超过 maxFails。
func (r *codeRepo) TakeAttempt(ctx context.Context, id uint64, maxFails int) (bool, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return false, err
	}
	res := db.Exec(
		"UPDATE verification_code SET fail_count = fail_count + 1 WHERE verification_code_id = ? AND used_at IS NULL AND fail_count < ?",
		id, maxFails)
	if res.Error != nil {
		return false, fmt.Errorf("verification: take attempt of code %d: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// ReturnAttempt 用一条带条件的 UPDATE 把验证码 id 的 fail_count 减一，已经是 0 时不改。
func (r *codeRepo) ReturnAttempt(ctx context.Context, id uint64) error {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return err
	}
	err = db.Exec(
		"UPDATE verification_code SET fail_count = fail_count - 1 WHERE verification_code_id = ? AND fail_count > 0", id).Error
	if err != nil {
		return fmt.Errorf("verification: return attempt of code %d: %w", id, err)
	}
	return nil
}

// Consume 在调用方的公共库事务里把验证码 codeID 标成在 now 用掉。已经用掉、已过期或不存在时返回 biz.ErrInvalidCode。
// 用一条带条件的 UPDATE 完成：两个事务同时用同一条验证码，后到的等前一个提交后改不到行，只有一个成功。
func (r *codeRepo) Consume(ctx context.Context, codeID uint64, now time.Time) error {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return err
	}
	res := db.Exec("UPDATE verification_code SET used_at = ? WHERE verification_code_id = ? AND used_at IS NULL AND expires_at > ?", now.UTC(), codeID, now.UTC())
	if res.Error != nil {
		return fmt.Errorf("verification: consume code %d: %w", codeID, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrInvalidCode
	}
	return nil
}
