package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// record 是表 tenant 的一行，每一列的意思见 migrations/default/ 里模块是 tenants 的迁移。
// RegistrantContact、DBName 只在注册时写，查租户的不用，不转进 biz.Tenant；is_test 不在这里，插入时用列的默认值 0。
type record struct {
	ID                uint64     `gorm:"column:tenant_id;primaryKey"` // 自增，插入后 gorm 填上
	Code              string     `gorm:"column:tenant_code"`
	Name              string     `gorm:"column:name"`
	RegistrantContact *string    `gorm:"column:registrant_contact"` // nil 写成 NULL，下面的指针也是
	Status            int8       `gorm:"column:status"`
	ExpiresAt         *time.Time `gorm:"column:expires_at"`
	DBName            *string    `gorm:"column:db_name"`
	TimeZone          string     `gorm:"column:time_zone"`
	CreatedAt         time.Time  `gorm:"column:created_at"`
	UpdatedAt         time.Time  `gorm:"column:updated_at"`
}

// TableName 返回表名 tenant。
func (record) TableName() string { return "tenant" }

// toBiz 把 record 转成 biz.Tenant。
func (rec record) toBiz() *biz.Tenant {
	t := &biz.Tenant{
		ID:        rec.ID,
		Code:      rec.Code,
		Name:      rec.Name,
		Status:    rec.Status,
		TimeZone:  rec.TimeZone,
		CreatedAt: rec.CreatedAt.UTC(),
		UpdatedAt: rec.UpdatedAt.UTC(),
	}
	if rec.ExpiresAt != nil {
		at := rec.ExpiresAt.UTC()
		t.ExpiresAt = &at
	}
	return t
}

// tenantRepo 是 biz.TenantRepo 的实现：读表 tenant。
type tenantRepo struct{}

// NewTenantRepo 返回在公共库上查租户的 biz.TenantRepo。
func NewTenantRepo() biz.TenantRepo { return &tenantRepo{} }

// FindByCode 返回编号是 code 的租户，没有时返回 biz.ErrNotFound。code 要先用 biz.NormalizeCode 整理：
// 库里存的是大写，有的数据库比较时分大小写。
func (r *tenantRepo) FindByCode(ctx context.Context, code string) (*biz.Tenant, error) {
	t, err := r.find(ctx, "tenant_code = ?", code)
	if err != nil && !errors.Is(err, biz.ErrNotFound) {
		return nil, fmt.Errorf("tenants: find by code %q: %w", code, err)
	}
	return t, err
}

// FindByID 返回租户 id，没有时返回 biz.ErrNotFound。
func (r *tenantRepo) FindByID(ctx context.Context, id uint64) (*biz.Tenant, error) {
	t, err := r.find(ctx, "tenant_id = ?", id)
	if err != nil && !errors.Is(err, biz.ErrNotFound) {
		return nil, fmt.Errorf("tenants: find by id %d: %w", id, err)
	}
	return t, err
}

// find 返回符合条件 cond 的那家租户，cond 是带一个 ? 的条件，arg 是它的参数。没有时返回 biz.ErrNotFound；
// 别的错误原样返回，由调用它的方法说明是按什么查的。停用的、到期的租户照样返回。
func (r *tenantRepo) find(ctx context.Context, cond string, arg any) (*biz.Tenant, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var rec record
	// 条件里的列都有唯一键，最多一行：用 Take，不用排序
	err = db.Where(cond, arg).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}
