package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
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

// toBiz 把 record 转成 biz.Code。
func (rec record) toBiz() *biz.Code {
	return &biz.Code{
		ID:          rec.ID,
		ContactType: rec.ContactType,
		Contact:     rec.Contact,
		Purpose:     rec.Purpose,
		CodeHash:    rec.CodeHash,
		FailCount:   rec.FailCount,
		ExpiresAt:   rec.ExpiresAt,
		UsedAt:      rec.UsedAt,
		CreatedAt:   rec.CreatedAt,
	}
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

// codeRepo 是 biz.CodeRepo 的实现：用 gorm 读写表 verification_code（表结构见 migrations/default 里模块是 verification 的迁移）。
// 错误的文字里不带手机号：它不会跟着错误进日志。
type codeRepo struct {
	data *Data
}

// NewCodeRepo 返回在 data 的公共库上存取的 biz.CodeRepo。
func NewCodeRepo(data *Data) biz.CodeRepo {
	return &codeRepo{data: data}
}

// Save 插入验证码 c，返回填上 ID 的整条记录，不修改 c。
func (r *codeRepo) Save(ctx context.Context, c *biz.Code) (*biz.Code, error) {
	rec := toRecord(c)
	if err := r.data.db.WithContext(ctx).Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("verification: create code: %w", err)
	}
	return rec.toBiz(), nil
}

// FindLatestByContact 返回号 contact 最新的一条，不分用途；一条都没有返回 biz.ErrNotFound。
func (r *codeRepo) FindLatestByContact(ctx context.Context, contact string) (*biz.Code, error) {
	return latest(r.data.db.WithContext(ctx).Where("contact = ?", contact))
}

// FindLatestByPurpose 返回号 contact、用途 purpose 最新的一条；一条都没有返回 biz.ErrNotFound。
func (r *codeRepo) FindLatestByPurpose(ctx context.Context, contact string, purpose int8) (*biz.Code, error) {
	return latest(r.data.db.WithContext(ctx).Where("contact = ? AND purpose = ?", contact, purpose))
}

// TakeAttempt 用一条带条件的 UPDATE 把验证码 id 的 fail_count 加一：没用掉、fail_count 小于 maxFails 才改。
// 同时来的几条 UPDATE 在这一行上排队，后面的按前面改过的值判断，所以 fail_count 不会超过 maxFails。
func (r *codeRepo) TakeAttempt(ctx context.Context, id uint64, maxFails int) (bool, error) {
	res := r.data.db.WithContext(ctx).Exec(
		"UPDATE verification_code SET fail_count = fail_count + 1 WHERE verification_code_id = ? AND used_at IS NULL AND fail_count < ?",
		id, maxFails)
	if res.Error != nil {
		return false, fmt.Errorf("verification: take attempt of code %d: %w", id, res.Error)
	}
	return res.RowsAffected > 0, nil
}

// ReturnAttempt 用一条带条件的 UPDATE 把验证码 id 的 fail_count 减一，已经是 0 时不改。
func (r *codeRepo) ReturnAttempt(ctx context.Context, id uint64) error {
	err := r.data.db.WithContext(ctx).Exec(
		"UPDATE verification_code SET fail_count = fail_count - 1 WHERE verification_code_id = ? AND fail_count > 0", id).Error
	if err != nil {
		return fmt.Errorf("verification: return attempt of code %d: %w", id, err)
	}
	return nil
}

// latest 返回 db 的条件选中的最新的一条（ID 最大的），没有时返回 biz.ErrNotFound。db 带着 ctx 和条件。
func latest(db *gorm.DB) (*biz.Code, error) {
	var rec record
	err := db.Order("verification_code_id DESC").Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("verification: find latest code: %w", err)
	}
	return rec.toBiz(), nil
}
