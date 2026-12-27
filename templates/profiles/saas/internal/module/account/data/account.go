package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
)

// record 是表 tenant_account 的一行里找账号要用的列，每一列的意思见项目迁移目录里模块是 account 的迁移。
// 不直接用 biz.Account：表结构和业务对象可以各自变化。
type record struct {
	ID                uint64 `gorm:"column:account_id;primaryKey"`
	TenantID          uint64
	AccountType       int8
	LoginName         string
	LoginNameType     int8
	Code              string
	PasswordHash      string // 库里是 NULL 时 gorm 读成空串
	Status            int8
	CredentialVersion uint32
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// TableName 返回表名 tenant_account，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "tenant_account" }

// toBiz 把 record 转成 biz.Account。
func (rec record) toBiz() *biz.Account {
	return &biz.Account{
		ID:                rec.ID,
		TenantID:          rec.TenantID,
		Type:              rec.AccountType,
		LoginName:         rec.LoginName,
		LoginNameType:     rec.LoginNameType,
		Code:              rec.Code,
		PasswordHash:      rec.PasswordHash,
		Status:            rec.Status,
		CredentialVersion: rec.CredentialVersion,
		CreatedAt:         rec.CreatedAt,
		UpdatedAt:         rec.UpdatedAt,
	}
}

// accountRepo 是 biz.AccountRepo 的实现：用 gorm 读表 tenant_account，不用缓存。
type accountRepo struct{}

// NewAccountRepo 返回在公共库上找账号的 biz.AccountRepo。
func NewAccountRepo() biz.AccountRepo {
	return &accountRepo{}
}

// FindByLoginName 在 ctx 的租户、类型是 accountType、没删的账号里按登录名找，loginName 是整理过的（小写）；
// 找不到返回 biz.ErrNotFound。条件是唯一键 uk_tenant_type_login_name 的四列，最多一行。
func (r *accountRepo) FindByLoginName(ctx context.Context, accountType int8, loginName string) (*biz.Account, error) {
	// 错误里不带登录名：它可能是手机号，不要跟着错误进日志
	return r.find(ctx, "find by login name", "account_type = ? AND login_name = ? AND is_del = 0", accountType, loginName)
}

// FindByID 在 ctx 的租户、没删的账号里按 id 找；找不到返回 biz.ErrNotFound，别家租户的账号也是找不到。
func (r *accountRepo) FindByID(ctx context.Context, id uint64) (*biz.Account, error) {
	return r.find(ctx, fmt.Sprintf("find %d", id), "account_id = ? AND is_del = 0", id)
}

// ListByIDs 返回 ctx 的租户、没删的账号里 id 在 ids 里的，按 id 从小到大排；没有的、删了的、别家租户的不在结果里。
// ids 不为空。
func (r *accountRepo) ListByIDs(ctx context.Context, ids []uint64) ([]*biz.Account, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var recs []record
	err = rows(db).Where("account_id IN ? AND is_del = 0", ids).Order("account_id").Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("account: list %d accounts: %w", len(ids), err)
	}
	accounts := make([]*biz.Account, len(recs))
	for i, rec := range recs {
		accounts[i] = rec.toBiz()
	}
	return accounts, nil
}

// find 在 ctx 的租户的账号里找符合条件 where 的那一个，找不到返回 biz.ErrNotFound；op 是在做什么，写在错误里。
func (r *accountRepo) find(ctx context.Context, op, where string, args ...any) (*biz.Account, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var rec record
	err = rows(db).Where(where, args...).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account: %s: %w", op, err)
	}
	return rec.toBiz(), nil
}
