package txn

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/isequence"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/account/biz"
)

const (
	// codeWidth 是账号编号的位数，前面补 0，如 00000001。
	codeWidth = 8
	// firstCredentialVersion 是新账号的凭证版本。
	firstCredentialVersion = 1
)

// NewAccount 是建账号要的内容，由调用方整理、校验好。
type NewAccount struct {
	// TenantID 是给哪家租户建，大于 0。
	TenantID uint64
	// LoginName 是登录名，存成小写（见 biz.NormalizeLoginName）。
	LoginName string
	// LoginNameType 是登录名是哪一种：biz.LoginNameCustom、biz.LoginNameMobile 或 biz.LoginNameEmail。
	LoginNameType int8
	// PasswordHash 是密码的哈希，算它很慢，要在事务外面算好；空串表示没有密码，存成 NULL。
	PasswordHash string
	// VerifiedContactType 是本人收过验证码的号的类型：icontact.Mobile 或 icontact.Email；0 表示没有，这时不看 VerifiedContact。
	VerifiedContactType int8
	// VerifiedContact 是本人收过验证码的手机号或邮箱，用 icontact.Normalize 整理过的。
	VerifiedContact string
	// Now 是现在的时间，写进创建时间和最后修改时间，存成 UTC、截到微秒。
	Now time.Time
}

// Created 是建好的账号。
type Created struct {
	// ID 是账号的 id。
	ID uint64
	// Code 是账号的编号，如 00000001。
	Code string
}

// record 是 CreateInternal 往表 tenant_account 插入的一行。没写的列 deleted_at 是 NULL。
type record struct {
	ID                  uint64 `gorm:"column:account_id;primaryKey"` // 自增，插入后 gorm 填上
	TenantID            uint64
	AccountType         int8
	LoginName           string
	LoginNameType       int8
	Code                string
	PasswordHash        *string // nil 写成 NULL，下面两个也是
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

// CreateInternal 在调用方的事务 tx 里给租户 in.TenantID 建一个内部账号，不看 ctx 里的租户。
// 新账号是启用的，凭证版本是 1，编号是这家的下一个，新租户的第一个是 00000001。
//
// 必须在事务里调：从领编号到事务结束，这家租户的别的账号都要等着才能建；事务回滚，编号也退回去。
// 同一家已经有用这个登录名、或者用这个验证过的号的内部账号时，返回数据库报的唯一键冲突。
func CreateInternal(tx *gorm.DB, in NewAccount) (*Created, error) {
	now := in.Now.UTC().Truncate(time.Microsecond)
	code, err := nextCode(tx, in.TenantID, now)
	if err != nil {
		return nil, fmt.Errorf("account: create internal account of tenant %d: %w", in.TenantID, err)
	}
	rec := record{
		TenantID:          in.TenantID,
		AccountType:       biz.TypeInternal,
		LoginName:         biz.NormalizeLoginName(in.LoginName),
		LoginNameType:     in.LoginNameType,
		Code:              code,
		Status:            biz.StatusEnabled,
		CredentialVersion: firstCredentialVersion,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if in.PasswordHash != "" {
		rec.PasswordHash = &in.PasswordHash
	}
	if in.VerifiedContactType != 0 {
		rec.VerifiedContactType, rec.VerifiedContact = &in.VerifiedContactType, &in.VerifiedContact
	}
	if err := tx.Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("account: create internal account of tenant %d: %w", in.TenantID, err)
	}
	return &Created{ID: rec.ID, Code: code}, nil
}

// nextCode 领租户 tenantID 的下一个账号编号；这家还没有号段（在建第一个账号）时先建好再领。
// 先查有没有，不靠 isequence.ErrNotDefined 判断：同时注册的几家会在 MySQL 上死锁，见 isequence.Next。
// 两个事务同时给一家建第一个账号时，后一个返回号段的主键冲突；注册时租户也在这个事务里刚建，不会撞上。
func nextCode(tx *gorm.DB, tenantID uint64, now time.Time) (string, error) {
	defined, err := isequence.Defined(tx, tenantID, isequence.AccountCode)
	if err != nil {
		return "", err
	}
	if !defined {
		rule := isequence.Rule{TenantID: tenantID, Name: isequence.AccountCode, PadWidth: codeWidth}
		if err := isequence.Define(tx, rule, now); err != nil {
			return "", err
		}
	}
	return isequence.Next(tx, tenantID, isequence.AccountCode, now)
}
