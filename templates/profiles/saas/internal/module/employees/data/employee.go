package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
)

// record 是表 tenant_employee 的一行里读员工要用的列。TenantID 只在本包里用，不交给上层。
type record struct {
	ID        uint64 `gorm:"column:employee_id;primaryKey"`
	TenantID  uint64
	AccountID uint64
	Name      string
	Mobile    string // Oracle 把空串存成 NULL，读出来还是空串，下面两个也是
	Email     string
	Position  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回表名 tenant_employee。
func (record) TableName() string { return "tenant_employee" }

// toBiz 把 record 转成 biz.Employee，账号和角色上的几项是空的。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.Employee {
	return &biz.Employee{
		ID:        rec.ID,
		AccountID: rec.AccountID,
		Name:      rec.Name,
		Mobile:    rec.Mobile,
		Email:     rec.Email,
		Position:  rec.Position,
		CreatedAt: rec.CreatedAt.UTC(),
		UpdatedAt: rec.UpdatedAt.UTC(),
	}
}

// employeeRepo 是 biz.EmployeeRepo 的实现：读写公共库的表 tenant_employee。
type employeeRepo struct{}

// NewEmployeeRepo 返回在公共库上存取员工的 biz.EmployeeRepo。
func NewEmployeeRepo() biz.EmployeeRepo { return &employeeRepo{} }

// Save 为指定租户的已有账号创建员工资料。
func (r *employeeRepo) Save(ctx context.Context, tenantID uint64, in *biz.Employee) (*biz.Employee, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	now := in.CreatedAt
	rec := record{
		TenantID:  tenantID,
		AccountID: in.AccountID,
		Name:      in.Name,
		Mobile:    in.Mobile,
		Email:     in.Email,
		Position:  in.Position,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("employees: create employee of account %d of tenant %d: %w", in.AccountID, tenantID, err)
	}
	return rec.toBiz(), nil
}

// Update 按 e.ID 更新姓名、手机号、邮箱、职务和修改时间，再读回整行返回。
// 当前租户没有这个员工时返回 biz.ErrNotFound。
func (r *employeeRepo) Update(ctx context.Context, e *biz.Employee) (*biz.Employee, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	// 用 map 只更新这几列，空串也会写进去；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
	err = rows(db).Where("employee_id = ?", e.ID).Updates(map[string]any{
		"name":       e.Name,
		"mobile":     e.Mobile,
		"email":      e.Email,
		"position":   e.Position,
		"updated_at": e.UpdatedAt,
	}).Error
	if err != nil {
		return nil, fmt.Errorf("employees: update %d: %w", e.ID, err)
	}
	// 读回整行，也用它判断员工是否存在：MySQL 默认只统计值真正变了的行
	rec, err := find(db, e.ID)
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID 返回当前租户的员工 id，没有时返回 biz.ErrNotFound。
func (r *employeeRepo) FindByID(ctx context.Context, id uint64) (*biz.Employee, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	rec, err := find(db, id)
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// List 按 ID 倒序返回当前租户第 page 页的 size 个员工，以及这家租户的员工总数。
func (r *employeeRepo) List(ctx context.Context, page, size int) ([]*biz.Employee, int64, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	var recs []record
	if err := rows(db).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("employees: count: %w", err)
	}
	err = rows(db).Order("employee_id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error
	if err != nil {
		return nil, 0, fmt.Errorf("employees: list: %w", err)
	}
	items := make([]*biz.Employee, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete 软删除当前租户的员工资料。
func (r *employeeRepo) Delete(ctx context.Context, id uint64, now time.Time) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	res := rows(db).Where("employee_id = ?", id).Updates(map[string]any{
		"is_del": id, "deleted_at": now, "updated_at": now,
	})
	if res.Error != nil {
		return fmt.Errorf("employees: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return nil
}

// find 在 db 上读当前租户的员工 id，没有时返回 biz.ErrNotFound。
func find(db *gorm.DB, id uint64) (record, error) {
	var rec record
	err := rows(db).Where("employee_id = ?", id).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("employees: get %d: %w", id, err)
	}
	return rec, nil
}
