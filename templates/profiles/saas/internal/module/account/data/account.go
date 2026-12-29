package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm/logger"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/isequence"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
)

// record 是表 tenant_account 的一行；新建时未写入的 deleted_at 为 NULL。
type record struct {
	ID                  uint64 `gorm:"column:account_id;primaryKey"` // 自增，插入后 gorm 填上
	TenantID            uint64
	AccountType         int8
	LoginName           string
	LoginNameType       int8
	Code                string
	PasswordHash        *string // nil 写成 NULL，两个验证联系方式的字段同理
	Status              int8
	IsDel               uint64
	CredentialVersion   uint32
	VerifiedContactType *int8
	VerifiedContact     *string
	// 时间由调用方给，关掉 gorm 的自动填：不然调用方忘了给 Now 时，gorm 会悄悄填上它自己取的当前时间
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
	UpdatedAt time.Time `gorm:"autoUpdateTime:false"`
}

// TableName 返回表名 tenant_account，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "tenant_account" }

// toBiz 把 record 转成 biz.Account。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.Account {
	a := &biz.Account{
		ID:                rec.ID,
		TenantID:          rec.TenantID,
		Type:              rec.AccountType,
		LoginName:         rec.LoginName,
		LoginNameType:     rec.LoginNameType,
		Code:              rec.Code,
		Status:            rec.Status,
		CredentialVersion: rec.CredentialVersion,
		CreatedAt:         rec.CreatedAt.UTC(),
		UpdatedAt:         rec.UpdatedAt.UTC(),
	}
	if rec.PasswordHash != nil {
		a.PasswordHash = *rec.PasswordHash
	}
	if rec.VerifiedContactType != nil && rec.VerifiedContact != nil {
		a.VerifiedContactType, a.VerifiedContact = *rec.VerifiedContactType, *rec.VerifiedContact
	}
	return a
}

// accountRepo 是 biz.AccountRepo 的实现：读写表 tenant_account，不用缓存。
type accountRepo struct{}

// NewAccountRepo 返回在公共库上管理账号的 biz.AccountRepo。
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
	db, err := idb.Public.DB(ctx)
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
	db, err := idb.Public.DB(ctx)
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

const (
	// codeWidth 是账号编号的位数，前面补 0，如 00000001。
	codeWidth = 8
	// internalWhere 是找某家租户里没删的那一个内部账号的条件，参数依次是租户 id、账号 id、biz.TypeInternal。
	internalWhere = "tenant_id = ? AND account_id = ? AND account_type = ? AND is_del = 0"
)

// Save 在调用方的公共库事务里给租户 in.TenantID 建一个内部账号，不看 ctx 里的租户。
// 新账号是启用的，凭证版本是 1，编号是这家的下一个，新租户的第一个是 00000001。
//
// 必须在事务里调：从领编号到事务结束，这家租户的别的账号都要等着才能建；事务回滚，编号也退回去。
// 同一家已经有用这个登录名、或者用这个验证过的号的内部账号时，返回数据库报的唯一键冲突。
func (r *accountRepo) Save(ctx context.Context, in *biz.Account) (*biz.Account, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	now := in.CreatedAt
	code, err := nextCode(ctx, in.TenantID, now)
	if err != nil {
		return nil, fmt.Errorf("account: create internal account of tenant %d: %w", in.TenantID, err)
	}
	rec := record{
		TenantID:          in.TenantID,
		AccountType:       in.Type,
		LoginName:         in.LoginName,
		LoginNameType:     in.LoginNameType,
		Code:              code,
		Status:            in.Status,
		CredentialVersion: in.CredentialVersion,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if in.PasswordHash != "" {
		rec.PasswordHash = &in.PasswordHash
	}
	if in.VerifiedContactType != 0 {
		rec.VerifiedContactType, rec.VerifiedContact = &in.VerifiedContactType, &in.VerifiedContact
	}
	// 插入失败的 SQL 和数据库报错可能带有手机号或密码哈希，账号写入时关闭 SQL 日志。
	if err := db.Session(&gorm.Session{Logger: logger.Discard}).Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("account: create internal account of tenant %d: %w", in.TenantID, err)
	}
	return rec.toBiz(), nil
}

// SetStatus 在调用方的公共库事务里把租户 tenantID 的内部账号 accountID 的状态改成 status（biz.StatusEnabled 或
// biz.StatusDisabled），最后修改时间改成 now（存成 UTC、截到微秒）。不看 ctx 里的租户。
// 没有这个账号、已经删了、是别家租户的或者是外部账号时返回 biz.ErrNotFound；状态本来就是 status 不算错。
//
// status 是停用时凭证版本加一，停用前发的 access token 带的是旧版本，账号重新启用后也不认。
// refresh token 要调用方在同一个事务里调 oauth 模块的 RevokeAccount 作废：停用时调一次，
// 从停用改回启用时再调一次（停用那一刻正在用密码登录的请求，可能在第一次作废之后才存下它的 refresh token）。
// 不作废的话，账号重新启用后旧的登录会复活。
func (r *accountRepo) SetStatus(ctx context.Context, tenantID, accountID uint64, status int8, now time.Time) error {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return err
	}
	// 先查有没有这个账号：MySQL 对没改动的行报 0 行受影响，不能靠受影响行数判断
	_, err = statusOf(db, tenantID, accountID)
	if errors.Is(err, biz.ErrNotFound) {
		return biz.ErrNotFound
	}
	if err == nil {
		set := "status = ?, updated_at = ?"
		if status == biz.StatusDisabled {
			// 凭证版本加一，停用前发的 access token 在账号重新启用后也不认
			set += ", credential_version = credential_version + 1"
		}
		err = db.Exec("UPDATE tenant_account SET "+set+" WHERE "+internalWhere,
			status, now.UTC().Truncate(time.Microsecond), tenantID, accountID, biz.TypeInternal).Error
	}
	if err != nil {
		return fmt.Errorf("account: set status of account %d of tenant %d: %w", accountID, tenantID, err)
	}
	return nil
}

// Delete 在调用方的公共库事务里软删租户 tenantID 的内部账号 accountID：is_del 写它自己的 account_id，
// deleted_at 和最后修改时间写 now（存成 UTC、截到微秒）。不看 ctx 里的租户。删掉以后同一个登录名能再建账号。
// 没有这个账号、已经删了、是别家租户的或者是外部账号时返回 biz.ErrNotFound。
//
// 同一个事务里要再调 oauth 模块的 RevokeAccount 作废它的登录。
func (r *accountRepo) Delete(ctx context.Context, tenantID, accountID uint64, now time.Time) error {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return err
	}
	now = now.UTC().Truncate(time.Microsecond)
	res := db.Exec("UPDATE tenant_account SET is_del = account_id, deleted_at = ?, updated_at = ? WHERE "+internalWhere,
		now, now, tenantID, accountID, biz.TypeInternal)
	if res.Error != nil {
		return fmt.Errorf("account: delete account %d of tenant %d: %w", accountID, tenantID, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return nil
}

// Enabled 在调用方的公共库事务里查租户 tenantID 的内部账号 accountID 能不能用：账号存在、没删、启用时返回 true。
// 不看 ctx 里的租户。没有这个账号、是别家租户的或者是外部账号时返回 false，不算错。
func (r *accountRepo) Enabled(ctx context.Context, tenantID, accountID uint64) (bool, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return false, err
	}
	status, err := statusOf(db, tenantID, accountID)
	if errors.Is(err, biz.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("account: check account %d of tenant %d: %w", accountID, tenantID, err)
	}
	return status == biz.StatusEnabled, nil
}

// statusOf 读租户 tenantID 里没删的内部账号 accountID 的状态；没有这个账号返回 biz.ErrNotFound。
func statusOf(db *gorm.DB, tenantID, accountID uint64) (int8, error) {
	var rec record
	err := db.Select("status").Where(internalWhere, tenantID, accountID, biz.TypeInternal).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, biz.ErrNotFound
	}
	return rec.Status, err
}

// nextCode 领租户 tenantID 的下一个账号编号；这家还没有号段（在建第一个账号）时先建好再领。
// 先查有没有，不靠 isequence.ErrNotDefined 判断：同时注册的几家会在 MySQL 上死锁，见 isequence.Next。
// 两个事务同时给一家建第一个账号时，后一个返回号段的主键冲突；注册时租户也在这个事务里刚建，不会撞上。
func nextCode(ctx context.Context, tenantID uint64, now time.Time) (string, error) {
	defined, err := isequence.Defined(ctx, idb.Public, tenantID, isequence.AccountCode)
	if err != nil {
		return "", err
	}
	if !defined {
		rule := isequence.Rule{TenantID: tenantID, Name: isequence.AccountCode, PadWidth: codeWidth}
		if err := isequence.Define(ctx, idb.Public, rule, now); err != nil {
			return "", err
		}
	}
	return isequence.Next(ctx, idb.Public, tenantID, isequence.AccountCode, now)
}
