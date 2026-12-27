package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accounttxn "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/txn"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/txn"
	oauthtxn "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/txn"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolestxn "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/txn"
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

// Save 在一个事务里给当前租户建 e 的内部账号和员工，返回保存后的员工（填上 ID、AccountID）。
// 新账号没有角色，不影响管理员的人数，所以不用先锁住角色分配。登录名撞上别的账号时返回数据库报的唯一键冲突。
func (r *employeeRepo) Save(ctx context.Context, e *biz.Employee, passwordHash string) (*biz.Employee, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return nil, err
	}
	// 建账号不写 SQL 日志：撞上唯一键不算故障，日志里的 SQL 和数据库报的错却都可能带着手机号。
	// 别的错误会返回，由调用方记
	account, err := accounttxn.CreateInternal(db.Session(&gorm.Session{Logger: logger.Discard}), accounttxn.NewAccount{
		TenantID:      tenantID,
		LoginName:     e.LoginName,
		LoginNameType: e.LoginNameType,
		PasswordHash:  passwordHash,
		Now:           e.CreatedAt,
	})
	if err != nil {
		return nil, fmt.Errorf("employees: create: %w", err)
	}
	saved := *e
	saved.AccountID = account.ID
	saved.ID, err = txn.Create(db, txn.NewEmployee{
		TenantID:  tenantID,
		AccountID: account.ID,
		Name:      e.Name,
		Mobile:    e.Mobile,
		Email:     e.Email,
		Position:  e.Position,
		Now:       e.CreatedAt,
	})
	if err != nil {
		return nil, fmt.Errorf("employees: create: %w", err)
	}
	return &saved, nil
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

// Disable 把员工 id 的账号改成停用，作废它的登录。
func (r *employeeRepo) Disable(ctx context.Context, operatorID, id uint64, now time.Time) (*biz.Employee, error) {
	return r.change(ctx, operatorID, id, false, func(db *gorm.DB, tenantID uint64, rec record) error {
		if err := accounttxn.SetStatus(db, tenantID, rec.AccountID, accountbiz.StatusDisabled, now); err != nil {
			return err
		}
		// 不作废的话，账号重新启用后旧的登录会复活
		return oauthtxn.RevokeAccount(db, tenantID, rec.AccountID, now)
	})
}

// Enable 把员工 id 的账号改成启用。原来是停用的话，再作废一次它的登录。
func (r *employeeRepo) Enable(ctx context.Context, operatorID, id uint64, now time.Time) (*biz.Employee, error) {
	return r.change(ctx, operatorID, id, true, func(db *gorm.DB, tenantID uint64, rec record) error {
		enabled, err := accounttxn.Enabled(db, tenantID, rec.AccountID)
		if err != nil {
			return err
		}
		if err := accounttxn.SetStatus(db, tenantID, rec.AccountID, accountbiz.StatusEnabled, now); err != nil {
			return err
		}
		if enabled { // 本来就启用着，现在的登录不动
			return nil
		}
		// 停用那一刻正在用密码登录的请求，可能在停用时作废之后才存下它的 refresh token
		return oauthtxn.RevokeAccount(db, tenantID, rec.AccountID, now)
	})
}

// Delete 软删员工 id 和他的账号，作废它的登录，摘掉它的角色。
func (r *employeeRepo) Delete(ctx context.Context, operatorID, id uint64, now time.Time) error {
	_, err := r.change(ctx, operatorID, id, false, func(db *gorm.DB, tenantID uint64, rec record) error {
		err := rows(db).Where("employee_id = ?", rec.ID).Updates(map[string]any{
			"is_del":     rec.ID,
			"deleted_at": now,
			"updated_at": now,
		}).Error
		if err != nil {
			return fmt.Errorf("employees: delete %d: %w", rec.ID, err)
		}
		if err := accounttxn.Delete(db, tenantID, rec.AccountID, now); err != nil {
			return err
		}
		if err := oauthtxn.RevokeAccount(db, tenantID, rec.AccountID, now); err != nil {
			return err
		}
		return rolestxn.RemoveAccount(db, tenantID, rec.AccountID)
	})
	return err
}

// SetRoles 把员工 id 的账号的角色整体换成 roleIDs；有不是当前租户的角色时返回 biz.ErrRoleNotFound。
func (r *employeeRepo) SetRoles(ctx context.Context, operatorID, id uint64, roleIDs []uint64, now time.Time) (*biz.Employee, error) {
	return r.change(ctx, operatorID, id, false, func(db *gorm.DB, tenantID uint64, rec record) error {
		err := rolestxn.SetAccountRoles(db, tenantID, rec.AccountID, roleIDs, now)
		if errors.Is(err, rolesbiz.ErrNotFound) {
			return biz.ErrRoleNotFound
		}
		return err
	})
}

// change 是停用、启用、删除、改角色共用的检查和写入步骤，顺序固定：
//
//  1. 锁住这家的角色分配（必须是第一条语句），同一家的这几种操作串行；
//  2. 复查操作人还是管理员而且账号启用，不是返回 biz.ErrAdminRequired。两个管理员同时互相停用时，后一个在这里
//     被挡住，所以一家至少剩一个管理员；
//  3. 找员工，没有返回 biz.ErrNotFound；allowSelf 为 false 时员工是操作人自己返回 biz.ErrCannotChangeSelf；
//  4. 调 do 干活。
//
// 返回改之前读到的员工；出错时什么都不改。
func (r *employeeRepo) change(ctx context.Context, operatorID, id uint64, allowSelf bool,
	do func(db *gorm.DB, tenantID uint64, rec record) error,
) (*biz.Employee, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := rolestxn.Lock(db, tenantID); err != nil {
		return nil, err
	}
	admin, err := rolestxn.IsAdmin(db, tenantID, operatorID)
	if err != nil {
		return nil, err
	}
	enabled, err := accounttxn.Enabled(db, tenantID, operatorID)
	if err != nil {
		return nil, err
	}
	if !admin || !enabled {
		return nil, biz.ErrAdminRequired
	}
	rec, err := find(db, id)
	if err != nil {
		return nil, err
	}
	if !allowSelf && rec.AccountID == operatorID {
		return nil, biz.ErrCannotChangeSelf
	}
	err = do(db, tenantID, rec)
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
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
