package txn

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// roleRecord 是 CreateAdmin 往表 tenant_role 插入的一行。
type roleRecord struct {
	ID       uint64 `gorm:"column:role_id;primaryKey"` // 自增，插入后 gorm 填上
	TenantID uint64
	Type     int8
	Audience int8
	AppID    uint64
	Code     string
	Name     string
	// 时间由调用方给，关掉 gorm 的自动填
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
	UpdatedAt time.Time `gorm:"autoUpdateTime:false"`
}

// TableName 返回表名 tenant_role。
func (roleRecord) TableName() string { return "tenant_role" }

// accountRoleRecord 是 SetAccountRoles 往表 tenant_account_role 插入的一行。
type accountRoleRecord struct {
	TenantID  uint64
	AccountID uint64
	RoleID    uint64
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
}

// TableName 返回表名 tenant_account_role。
func (accountRoleRecord) TableName() string { return "tenant_account_role" }

// Lock 在调用方的公共库事务里锁住租户 tenantID 的角色分配，到事务结束才放开：同一家的别的事务走到这里要等着。
// 做法是原样更新它的系统角色那一行，各种数据库上都会拿到行锁（SQLite 是整个库的写锁）。
// 这家还没有系统角色时什么都锁不到，也不返回错误。
//
// 必须是事务里的第一条语句：MySQL 的事务默认按第一次查询时的样子读数据（可重复读），
// 先查了别的再来拿锁，就看不到前一个事务提交的结果。
func Lock(ctx context.Context, tenantID uint64) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	err = db.Exec("UPDATE tenant_role SET updated_at = updated_at WHERE tenant_id = ? AND type = ?",
		tenantID, biz.TypeSystem).Error
	if err != nil {
		return fmt.Errorf("roles: lock tenant %d: %w", tenantID, err)
	}
	return nil
}

// CreateAdmin 在调用方的公共库事务里给租户 tenantID 建系统角色（编码 biz.CodeAdmin，名字不存库），返回它的 ID。
// now 是创建时间，存成 UTC、截到微秒。这家已经有系统角色时返回数据库报的唯一键冲突。
func CreateAdmin(ctx context.Context, tenantID uint64, now time.Time) (uint64, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return 0, err
	}
	now = now.UTC().Truncate(time.Microsecond)
	rec := roleRecord{
		TenantID:  tenantID,
		Type:      biz.TypeSystem,
		Audience:  biz.AudienceInternal,
		Code:      biz.CodeAdmin,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(&rec).Error; err != nil {
		return 0, fmt.Errorf("roles: create the admin role of tenant %d: %w", tenantID, err)
	}
	return rec.ID, nil
}

// IsAdmin 在当前公共库中查租户 tenantID 的账号 accountID 分没分系统角色。没有这个账号时返回 false，不算错。
func IsAdmin(ctx context.Context, tenantID, accountID uint64) (bool, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return false, err
	}
	var n int64
	err = db.Raw("SELECT COUNT(*) FROM tenant_account_role ar JOIN tenant_role r ON r.role_id = ar.role_id"+
		" WHERE ar.tenant_id = ? AND ar.account_id = ? AND r.tenant_id = ? AND r.type = ?",
		tenantID, accountID, tenantID, biz.TypeSystem).Scan(&n).Error
	if err != nil {
		return false, fmt.Errorf("roles: check account %d of tenant %d: %w", accountID, tenantID, err)
	}
	return n > 0, nil
}

// SetAccountRoles 在调用方的公共库事务里把租户 tenantID 的账号 accountID 的角色整体换成 roleIDs，分配时间是 now
// （存成 UTC、截到微秒）。roleIDs 里重复的只算一次，空的表示一个都不分。
// roleIDs 里有一个不是这家的内部角色时返回 biz.ErrNotFound，什么都不改。
//
// 不检查账号在不在、是不是这家的，由调用方查好；事务的第一条语句要调 Lock，见包文档。
func SetAccountRoles(ctx context.Context, tenantID, accountID uint64, roleIDs []uint64, now time.Time) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	now = now.UTC().Truncate(time.Microsecond)
	ids := slices.Compact(slices.Sorted(slices.Values(roleIDs)))
	if len(ids) > 0 {
		var n int64
		err := db.Raw("SELECT COUNT(*) FROM tenant_role WHERE tenant_id = ? AND audience = ? AND role_id IN ?",
			tenantID, biz.AudienceInternal, ids).Scan(&n).Error
		if err != nil {
			return fmt.Errorf("roles: find roles of tenant %d: %w", tenantID, err)
		}
		if n != int64(len(ids)) {
			return biz.ErrNotFound
		}
	}
	if err := RemoveAccount(ctx, tenantID, accountID); err != nil {
		return err
	}
	// 一行一行插：一个账号的角色很少，各种数据库批量插入的写法不一样
	for _, roleID := range ids {
		rec := accountRoleRecord{TenantID: tenantID, AccountID: accountID, RoleID: roleID, CreatedAt: now}
		if err := db.Create(&rec).Error; err != nil {
			return fmt.Errorf("roles: assign role %d to account %d of tenant %d: %w", roleID, accountID, tenantID, err)
		}
	}
	return nil
}

// RemoveAccount 在调用方的公共库事务里删掉租户 tenantID 的账号 accountID 的全部角色分配，本来没有时什么都不做。
// 事务的第一条语句要调 Lock，见包文档。
func RemoveAccount(ctx context.Context, tenantID, accountID uint64) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	// 先查出分了哪些，再按主键一行一行删。不能直接按账号删：一行都没有时 MySQL 会锁住索引上的一段空隙，
	// 别的事务往那里插要等着，几个事务互相等就是死锁（几家同时注册时会遇到）
	var roleIDs []uint64
	err = db.Raw("SELECT role_id FROM tenant_account_role WHERE tenant_id = ? AND account_id = ?", tenantID, accountID).
		Scan(&roleIDs).Error
	if err != nil {
		return fmt.Errorf("roles: find the roles of account %d of tenant %d: %w", accountID, tenantID, err)
	}
	for _, roleID := range roleIDs {
		err := db.Exec("DELETE FROM tenant_account_role WHERE account_id = ? AND role_id = ? AND tenant_id = ?",
			accountID, roleID, tenantID).Error
		if err != nil {
			return fmt.Errorf("roles: remove role %d of account %d of tenant %d: %w", roleID, accountID, tenantID, err)
		}
	}
	return nil
}
