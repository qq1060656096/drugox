package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/txn"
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
	AccountID uint64
	RoleID    uint64
}

// TableName 返回表名 tenant_account_role。
func (accountRoleRecord) TableName() string { return "tenant_account_role" }

// roleRepo 是 biz.RoleRepo 的实现：读写表 tenant_role，读表 tenant_account_role。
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
	// 必须是事务里的第一条语句，见 txn.Lock
	if err := txn.Lock(db, tenantID); err != nil {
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
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return false, err
	}
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return false, err
	}
	return txn.IsAdmin(db, tenantID, accountID)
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
