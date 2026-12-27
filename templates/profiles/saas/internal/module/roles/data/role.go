package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// record 是表 tenant_role 的一行。TenantID、Audience、AppID 只在本包里用，不交给上层。
type record struct {
	ID        uint64 `gorm:"column:role_id;primaryKey"`
	TenantID  uint64
	Type      int8
	Audience  int8
	AppID     uint64 // 只有应用角色才填，本模块建的是 0
	Code      string
	Name      string // 系统角色的是空串；Oracle 把空串存成 NULL，读出来还是空串
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回表名 tenant_role。
func (record) TableName() string { return "tenant_role" }

// toBiz 把 record 转成 biz.Role。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.Role {
	return &biz.Role{
		ID:        rec.ID,
		Type:      rec.Type,
		Code:      rec.Code,
		Name:      rec.Name,
		CreatedAt: rec.CreatedAt.UTC(),
		UpdatedAt: rec.UpdatedAt.UTC(),
	}
}

// toRecord 把 biz.Role 转成租户 tenantID 的 record：本模块建的都是内部角色。
func toRecord(tenantID uint64, r *biz.Role) record {
	return record{
		ID:        r.ID,
		TenantID:  tenantID,
		Type:      r.Type,
		Audience:  biz.AudienceInternal,
		Code:      r.Code,
		Name:      r.Name,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

// accountRoleRecord 是表 tenant_account_role 的一行。
type accountRoleRecord struct {
	TenantID  uint64
	AccountID uint64
	RoleID    uint64
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
}

// TableName 返回表名 tenant_account_role。
func (accountRoleRecord) TableName() string { return "tenant_account_role" }

// roleRepo 是 biz.RoleRepo 的实现：读写表 tenant_role 和 tenant_account_role。
type roleRepo struct{}

// NewRoleRepo 返回在公共库上存取角色的 biz.RoleRepo。
func NewRoleRepo() biz.RoleRepo { return &roleRepo{} }

// Save 给当前租户插入角色 role，返回保存后的整个角色（填上 ID）。编码被占时返回 biz.ErrCodeTaken。
func (r *roleRepo) Save(ctx context.Context, role *biz.Role) (*biz.Role, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkCode(db, role.Code, 0); err != nil {
		return nil, err
	}
	rec := toRecord(tenantID, role)
	if err := db.Create(&rec).Error; err != nil { // 时间不是零值，gorm 不会再自动设置
		return nil, writeError(ctx, fmt.Errorf("roles: create %q: %w", rec.Code, err), role.Code, 0)
	}
	return rec.toBiz(), nil
}

// Update 按 role.ID 更新编码、名字和修改时间，再读回整行返回。
// 当前租户没有这个角色时返回 biz.ErrNotFound，编码被别的角色占了时返回 biz.ErrCodeTaken。
func (r *roleRepo) Update(ctx context.Context, role *biz.Role) (*biz.Role, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	if err := checkCode(db, role.Code, role.ID); err != nil {
		return nil, err
	}
	err = rows(db).Where("role_id = ?", role.ID).Updates(map[string]any{
		"code":       role.Code,
		"name":       role.Name,
		"updated_at": role.UpdatedAt,
	}).Error
	if err != nil {
		return nil, writeError(ctx, fmt.Errorf("roles: update %d: %w", role.ID, err), role.Code, role.ID)
	}
	// 读回整行，也用它判断角色是否存在：MySQL 默认只统计值真正变了的行
	rec, err := find(db, role.ID)
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// writeError 复查角色编码，别人刚占用了同一个编码时返回 biz.ErrCodeTaken。
func writeError(ctx context.Context, err error, code string, exceptID uint64) error {
	return iscope.Recheck(ctx, err, func(ctx context.Context) error {
		db, err := iscope.DB(ctx, iscope.Public)
		if err != nil {
			return err
		}
		if errors.Is(checkCode(db, code, exceptID), biz.ErrCodeTaken) {
			return biz.ErrCodeTaken
		}
		return nil
	})
}

// checkCode 在 db 上查当前租户有没有 exceptID 以外的角色用了编码 code，用了返回 biz.ErrCodeTaken。
func checkCode(db *gorm.DB, code string, exceptID uint64) error {
	var n int64
	if err := rows(db).Where("code = ? AND role_id <> ?", code, exceptID).Count(&n).Error; err != nil {
		return fmt.Errorf("roles: find code %q: %w", code, err)
	}
	if n > 0 {
		return biz.ErrCodeTaken
	}
	return nil
}

// FindByID 返回当前租户的角色 id，没有时返回 biz.ErrNotFound。
func (r *roleRepo) FindByID(ctx context.Context, id uint64) (*biz.Role, error) {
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

// List 返回当前租户的全部角色：系统角色在最前，其余按 ID 从小到大。
func (r *roleRepo) List(ctx context.Context) ([]*biz.Role, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var recs []record
	err = ordered(rows(db)).Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("roles: list: %w", err)
	}
	roles := make([]*biz.Role, len(recs))
	for i, rec := range recs {
		roles[i] = rec.toBiz()
	}
	return roles, nil
}

// ordered 给角色的查询加上顺序：系统角色在最前，其余按 ID 从小到大。
func ordered(q *gorm.DB) *gorm.DB {
	// biz.TypeSystem 是 1
	return q.Order("CASE WHEN type = 1 THEN 0 ELSE 1 END, role_id")
}

// Delete 删除当前租户的角色 id：先锁住这家的分配（和分角色的事务串行），没有账号分着它才删。
// 没有这个角色返回 biz.ErrNotFound，还分给账号返回 biz.ErrInUse。
func (r *roleRepo) Delete(ctx context.Context, id uint64) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return err
	}
	// 必须是事务里的第一条语句，见 r.Lock
	if err := r.Lock(ctx, tenantID); err != nil {
		return err
	}
	var n int64
	if err := assignments(db).Where("role_id = ?", id).Count(&n).Error; err != nil {
		return fmt.Errorf("roles: count accounts of role %d: %w", id, err)
	}
	if n > 0 {
		return biz.ErrInUse
	}
	res := rows(db).Where("role_id = ?", id).Delete(&record{})
	if res.Error != nil {
		return fmt.Errorf("roles: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return nil
}

// IsAdmin 报告当前租户的账号 accountID 分没分系统角色。
func (r *roleRepo) IsAdmin(ctx context.Context, accountID uint64) (bool, error) {
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return false, err
	}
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

// ListByAccounts 返回当前租户 accountIDs 里各账号分到的角色，顺序和 List 一样；没分角色的账号不在返回里。
func (r *roleRepo) ListByAccounts(ctx context.Context, accountIDs []uint64) (map[uint64][]*biz.Role, error) {
	out := map[uint64][]*biz.Role{}
	if len(accountIDs) == 0 {
		return out, nil
	}
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var links []accountRoleRecord
	var recs []record
	if err := assignments(db).Where("account_id IN ?", accountIDs).Find(&links).Error; err != nil {
		return nil, fmt.Errorf("roles: list assignments: %w", err)
	}
	if len(links) == 0 {
		return out, nil
	}
	// 用子查询，不把查到的角色 ID 一个个列出来：一页账号的分配可能上千条，Oracle 23ai 以前 IN 的列表最多 1000 项
	assigned := assignments(db).Select("role_id").Where("account_id IN ?", accountIDs)
	err = ordered(rows(db)).Where("role_id IN (?)", assigned).Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("roles: list roles of accounts: %w", err)
	}
	holders := map[uint64][]uint64{} // 角色 ID → 分到它的账号 ID
	for _, link := range links {
		holders[link.RoleID] = append(holders[link.RoleID], link.AccountID)
	}
	for _, rec := range recs {
		for _, accountID := range holders[rec.ID] {
			out[accountID] = append(out[accountID], rec.toBiz())
		}
	}
	return out, nil
}

// find 在 db 上读当前租户的角色 id，没有时返回 biz.ErrNotFound。
func find(db *gorm.DB, id uint64) (record, error) {
	var rec record
	err := rows(db).Where("role_id = ?", id).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("roles: get %d: %w", id, err)
	}
	return rec, nil
}

// Lock 在调用方的公共库事务里锁住租户 tenantID 的角色分配，到事务结束才放开：同一家的别的事务走到这里要等着。
// 做法是原样更新它的系统角色那一行，各种数据库上都会拿到行锁（SQLite 是整个库的写锁）。
// 这家还没有系统角色时什么都锁不到，也不返回错误。
//
// 必须是事务里的第一条语句：MySQL 的事务默认按第一次查询时的样子读数据（可重复读），
// 先查了别的再来拿锁，就看不到前一个事务提交的结果。
func (r *roleRepo) Lock(ctx context.Context, tenantID uint64) error {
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

// CreateAdmin 将新租户的管理员角色写入公共库。
func (r *roleRepo) CreateAdmin(ctx context.Context, tenantID uint64, role *biz.Role) (uint64, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return 0, err
	}
	rec := toRecord(tenantID, role)
	if err := db.Create(&rec).Error; err != nil {
		return 0, fmt.Errorf("roles: create the admin role of tenant %d: %w", tenantID, err)
	}
	return rec.ID, nil
}

// SetAccountRoles 在调用方的公共库事务里把租户 tenantID 的账号 accountID 的角色整体换成 roleIDs，分配时间是 now
// （存成 UTC、截到微秒）。roleIDs 里重复的只算一次，空的表示一个都不分。
// roleIDs 里有一个不是这家的内部角色时返回 biz.ErrNotFound，什么都不改。
//
// 不检查账号在不在、是不是这家的，由调用方查好；修改已有租户时，事务的第一条语句要调 Lock。
func (r *roleRepo) SetAccountRoles(ctx context.Context, tenantID, accountID uint64, roleIDs []uint64, now time.Time) error {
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
	if err := r.RemoveAccount(ctx, tenantID, accountID); err != nil {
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
// 修改已有租户时，事务的第一条语句要调 Lock。
func (r *roleRepo) RemoveAccount(ctx context.Context, tenantID, accountID uint64) error {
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
