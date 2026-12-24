package txn_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/account/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/account/txn"
)

// createdAt 是测试里传给 CreateInternal 的时刻：写死成一个过去的时刻，带微秒。
// 读回来和它一样，说明存的是传进去的时刻，不是建账号当时的时间，微秒也没丢。
var createdAt = time.Date(2026, 1, 1, 8, 30, 15, 123456000, time.UTC)

// stored 是从表 tenant_account 读回来的一行。列在这里另写一遍，不用 txn 包插入用的 record：
// 那边写错了列，这里能查出来。库里可以是 NULL 的列用指针，NULL 读出来是 nil；
// 文字列在 Oracle 上读出来是空字符串，要查是不是 NULL 时用 IS NULL。
type stored struct {
	AccountID           uint64
	TenantID            uint64
	AccountType         int8
	LoginName           string
	LoginNameType       int8
	Code                string
	PasswordHash        *string
	Status              int8
	IsDel               uint64
	DeletedAt           *time.Time
	CredentialVersion   uint32
	VerifiedContactType *int8
	VerifiedContact     *string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// open 建好公共库、放三个租户，返回账号模块用的库。
func open(t *testing.T) *idb.DB {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return idb.New(dbs, data.Tenancy)
}

// byMobile 返回给租户 tenantID 建账号要的内容：用手机号 mobile 注册的人，登录名和验证过的号都是它。
func byMobile(tenantID uint64, mobile string) txn.NewAccount {
	return txn.NewAccount{
		TenantID:            tenantID,
		LoginName:           mobile,
		LoginNameType:       biz.LoginNameMobile,
		PasswordHash:        "hash-of-" + mobile,
		VerifiedContactType: icontact.Mobile,
		VerifiedContact:     mobile,
		Now:                 createdAt,
	}
}

// byName 返回给租户 tenantID 建账号要的内容：登录名 name 是自己起的，没有密码，也没有验证过的号。
func byName(tenantID uint64, name string) txn.NewAccount {
	return txn.NewAccount{TenantID: tenantID, LoginName: name, LoginNameType: biz.LoginNameCustom, Now: createdAt}
}

// create 开一个事务建一个内部账号，成功了就提交。给哪家建看 in.TenantID，ctx 里没有租户。
func create(t *testing.T, db *idb.DB, in txn.NewAccount) (created *txn.Created, err error) {
	t.Helper()
	err = db.Transaction(t.Context(), func(tx *gorm.DB) (err error) {
		created, err = txn.CreateInternal(tx, in)
		return err
	})
	return created, err
}

// mustCreate 同 create，建不出来时测试失败。
func mustCreate(t *testing.T, db *idb.DB, in txn.NewAccount) *txn.Created {
	t.Helper()
	created, err := create(t, db, in)
	require.NoError(t, err)
	return created
}

// load 从表里读账号 id 的那一行。
func load(t *testing.T, db *idb.DB, id uint64) stored {
	t.Helper()
	var row stored
	require.NoError(t, db.Use(t.Context(), func(tx *gorm.DB) error {
		return tx.Table("tenant_account").Where("account_id = ?", id).Take(&row).Error
	}))
	return row
}

// count 返回租户 tenantID 的账号有几个，删了的也算。
func count(t *testing.T, db *idb.DB, tenantID uint64) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Use(t.Context(), func(tx *gorm.DB) error {
		return tx.Raw("SELECT COUNT(*) FROM tenant_account WHERE tenant_id = ?", tenantID).Scan(&n).Error
	}))
	return n
}

// TestCreateInternal 检查新租户的第一个账号：编号是 00000001，库里那一行每一列都对。
func TestCreateInternal(t *testing.T) {
	db := open(t)
	in := byMobile(1, "13800000000")
	in.Now = createdAt.In(time.FixedZone("UTC+8", 8*60*60)).Add(789 * time.Nanosecond) // 存成 UTC、截到微秒

	created := mustCreate(t, db, in)
	require.NotZero(t, created.ID)
	assert.Equal(t, "00000001", created.Code)

	row := load(t, db, created.ID)
	assert.True(t, createdAt.Equal(row.CreatedAt), "created_at is %s, want %s", row.CreatedAt, createdAt)
	assert.True(t, createdAt.Equal(row.UpdatedAt), "updated_at is %s, want %s", row.UpdatedAt, createdAt)
	hash, contactType, contact := "hash-of-13800000000", icontact.Mobile, "13800000000"
	assert.Equal(t, stored{
		AccountID:           created.ID,
		TenantID:            1,
		AccountType:         biz.TypeInternal,
		LoginName:           "13800000000",
		LoginNameType:       biz.LoginNameMobile,
		Code:                "00000001",
		PasswordHash:        &hash,
		Status:              biz.StatusEnabled,
		CredentialVersion:   1,
		VerifiedContactType: &contactType,
		VerifiedContact:     &contact,
		CreatedAt:           row.CreatedAt, // 上面比过了，各种数据库读回来的时区不一样
		UpdatedAt:           row.UpdatedAt,
	}, row)
}

// TestCreateInternalWithoutOptional 检查没有密码、没有验证过的号时这几列都是 NULL，同一家可以有几个这样的账号；
// 登录名存成小写。
func TestCreateInternalWithoutOptional(t *testing.T) {
	db := open(t)
	row := load(t, db, mustCreate(t, db, byName(1, "Wang")).ID)
	assert.Equal(t, "wang", row.LoginName, "stored in lower case")
	assert.Equal(t, biz.LoginNameCustom, row.LoginNameType)
	// 让数据库判断是不是 NULL，不看读回来的指针：Oracle 的驱动把 NULL 的文字列读成空字符串
	for _, column := range []string{"password_hash", "verified_contact_type", "verified_contact"} {
		var n int64
		require.NoError(t, db.Use(t.Context(), func(tx *gorm.DB) error {
			return tx.Table("tenant_account").Where("account_id = ? AND "+column+" IS NULL", row.AccountID).Count(&n).Error
		}))
		assert.EqualValues(t, 1, n, "%s is NULL", column)
	}

	mustCreate(t, db, byName(1, "li"))
	assert.EqualValues(t, 2, count(t, db, 1))
}

// TestCreateInternalCode 检查编号每家各数各的：一家连建两个是 00000001、00000002，另一家从 00000001 开始，
// 两家可以用同一个登录名。
func TestCreateInternalCode(t *testing.T) {
	db := open(t)
	assert.Equal(t, "00000001", mustCreate(t, db, byMobile(1, "13800000000")).Code)
	assert.Equal(t, "00000002", mustCreate(t, db, byMobile(1, "13900000000")).Code)

	other := mustCreate(t, db, byMobile(2, "13800000000"))
	assert.Equal(t, "00000001", other.Code, "another tenant starts from its own first number")
	assert.Equal(t, uint64(2), load(t, db, other.ID).TenantID)
}

// TestCreateInternalTwiceInTransaction 检查一个事务里连建两个账号：号段是这个事务自己刚建的，也能接着领。
func TestCreateInternalTwiceInTransaction(t *testing.T) {
	db := open(t)
	require.NoError(t, db.Transaction(t.Context(), func(tx *gorm.DB) error {
		for i, mobile := range []string{"13800000000", "13900000000"} {
			created, err := txn.CreateInternal(tx, byMobile(1, mobile))
			if err != nil {
				return err
			}
			assert.Equal(t, []string{"00000001", "00000002"}[i], created.Code)
		}
		return nil
	}))
	assert.EqualValues(t, 2, count(t, db, 1))
}

// TestCreateInternalIgnoresContextTenant 检查给哪家建看参数，不看 ctx 里的租户。
func TestCreateInternalIgnoresContextTenant(t *testing.T) {
	db := open(t)
	require.NoError(t, db.Transaction(idbtest.Context(t, 2), func(tx *gorm.DB) error {
		_, err := txn.CreateInternal(tx, byMobile(1, "13800000000"))
		return err
	}))
	assert.EqualValues(t, 1, count(t, db, 1))
	assert.Zero(t, count(t, db, 2))
}

// TestCreateInternalDuplicate 检查同一家的登录名（不分大小写）、验证过的号重复时建不出来；
// 失败的那一次什么都没留下，领的编号也退回去了。
func TestCreateInternalDuplicate(t *testing.T) {
	db := open(t)
	mustCreate(t, db, byMobile(1, "13800000000"))
	mustCreate(t, db, byName(1, "wang"))
	sameContact := byMobile(1, "13800000000")
	sameContact.LoginName = "boss"

	for name, in := range map[string]txn.NewAccount{
		"same login name":              byName(1, "wang"),
		"login name in another case":   byName(1, "WANG"),
		"same verified contact":        sameContact,
		"same login name and contacts": byMobile(1, "13800000000"),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := create(t, db, in)
			require.Error(t, err)
			assert.EqualValues(t, 2, count(t, db, 1))
		})
	}
	assert.Equal(t, "00000003", mustCreate(t, db, byName(1, "li")).Code, "the codes taken by the failed transactions are given back")
}

// TestCreateInternalRollback 检查调用方的事务回滚后，账号和这家刚建的号段都没留下，下一次建拿到的还是第一个编号。
func TestCreateInternalRollback(t *testing.T) {
	db := open(t)
	errAbort := errors.New("abort")
	err := db.Transaction(t.Context(), func(tx *gorm.DB) error {
		created, err := txn.CreateInternal(tx, byMobile(1, "13800000000"))
		if err != nil {
			return err
		}
		assert.Equal(t, "00000001", created.Code)
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	assert.Zero(t, count(t, db, 1), "the account is gone with the transaction")

	assert.Equal(t, "00000001", mustCreate(t, db, byMobile(1, "13800000000")).Code, "the code is given back")
}
