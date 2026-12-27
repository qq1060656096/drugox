package txn

import (
	"context"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
)

// NewEmployee 是建员工要的内容，由调用方整理、校验好。
type NewEmployee struct {
	// TenantID 是给哪家租户建，大于 0。
	TenantID uint64
	// AccountID 是他登录用的账号，同一个事务里或者之前已经建好的。
	AccountID uint64
	// Name 是姓名。
	Name string
	// Mobile 是手机号，用 icontact.Normalize 整理过的，可以为空。
	Mobile string
	// Email 是邮箱，小写，可以为空。
	Email string
	// Position 是职务，可以为空。
	Position string
	// Now 是现在的时间，写进创建时间和最后修改时间，存成 UTC、截到微秒。
	Now time.Time
}

// record 是 Create 往表 tenant_employee 插入的一行，没写的列 is_del 是 0、deleted_at 是 NULL。
type record struct {
	ID        uint64 `gorm:"column:employee_id;primaryKey"` // 自增，插入后 gorm 填上
	TenantID  uint64
	AccountID uint64
	Name      string
	Mobile    string // 空串在 Oracle 上存成 NULL，下面两个也是
	Email     string
	Position  string
	// 时间由调用方给，关掉 gorm 的自动填：不然调用方忘了给 Now 时，gorm 会悄悄填上它自己取的当前时间
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
	UpdatedAt time.Time `gorm:"autoUpdateTime:false"`
}

// TableName 返回表名 tenant_employee。
func (record) TableName() string { return "tenant_employee" }

// Create 在调用方的公共库事务里建一个员工，返回员工的 ID。不看 ctx 里的租户，不检查账号在不在、是不是这家的。
// 这个账号已经有没删的员工时返回数据库报的唯一键冲突。
func Create(ctx context.Context, in NewEmployee) (uint64, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return 0, err
	}
	now := in.Now.UTC().Truncate(time.Microsecond)
	rec := record{
		TenantID:  in.TenantID,
		AccountID: in.AccountID,
		Name:      in.Name,
		Mobile:    in.Mobile,
		Email:     in.Email,
		Position:  in.Position,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(&rec).Error; err != nil {
		return 0, fmt.Errorf("employees: create employee of account %d of tenant %d: %w", in.AccountID, in.TenantID, err)
	}
	return rec.ID, nil
}
