package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
)

// createdAt 是测试里传给 CreateInternal 的时刻：写死成一个过去的时刻，带微秒。
// 读回来和它一样，说明存的是传进去的时刻，不是建账号当时的时间，微秒也没丢。
var createdAt = time.Date(2026, 1, 1, 8, 30, 15, 123456000, time.UTC)

// stored 是从表 tenant_account 读回来的一行。列在这里另写一遍，不用仓储插入用的 record：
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
func open(t *testing.T) *mdb.Manager {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return dbs
}

// byMobile 返回给租户 tenantID 建账号要的内容：用手机号 mobile 注册的人，登录名和验证过的号都是它。
func byMobile(tenantID uint64, mobile string) biz.CreateInternalParams {
	return biz.CreateInternalParams{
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
func byName(tenantID uint64, name string) biz.CreateInternalParams {
	return biz.CreateInternalParams{TenantID: tenantID, LoginName: name, LoginNameType: biz.LoginNameCustom, Now: createdAt}
}

// create 开一个事务建一个内部账号，成功了就提交。给哪家建看 in.TenantID，ctx 里没有租户。
func create(t *testing.T, db *mdb.Manager, in biz.CreateInternalParams) (created *biz.Account, err error) {
	t.Helper()
	err = inTx(t, db, func(ctx context.Context) (err error) {
		created, err = biz.NewAccountUsecase(data.NewAccountRepo()).CreateInternal(ctx, in)
		return err
	})
	return created, err
}

// mustCreate 同 create，建不出来时测试失败。
func mustCreate(t *testing.T, db *mdb.Manager, in biz.CreateInternalParams) *biz.Account {
	t.Helper()
	created, err := create(t, db, in)
	require.NoError(t, err)
	return created
}

// load 从表里读账号 id 的那一行。
func load(t *testing.T, db *mdb.Manager, id uint64) stored {
	t.Helper()
	var row stored
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Table("tenant_account").Where("account_id = ?", id).Take(&row).Error)
	return row
}

// count 返回租户 tenantID 的账号有几个，删了的也算。
func count(t *testing.T, db *mdb.Manager, tenantID uint64) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Raw("SELECT COUNT(*) FROM tenant_account WHERE tenant_id = ?", tenantID).Scan(&n).Error)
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
		require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Table("tenant_account").Where("account_id = ? AND "+column+" IS NULL", row.AccountID).Count(&n).Error)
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
	require.NoError(t, inTx(t, db, func(ctx context.Context) error {
		for i, mobile := range []string{"13800000000", "13900000000"} {
			created, err := biz.NewAccountUsecase(data.NewAccountRepo()).CreateInternal(ctx, byMobile(1, mobile))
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
	require.NoError(t, idb.Public.Transaction(idb.Public.WithDB(idbtest.Context(t, 2), db.MustDefault().DB()), func(ctx context.Context) error {
		_, err := biz.NewAccountUsecase(data.NewAccountRepo()).CreateInternal(ctx, byMobile(1, "13800000000"))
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

	for name, in := range map[string]biz.CreateInternalParams{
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
	err := inTx(t, db, func(ctx context.Context) error {
		created, err := biz.NewAccountUsecase(data.NewAccountRepo()).CreateInternal(ctx, byMobile(1, "13800000000"))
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

// changedAt 是测试里停用、启用、删除账号的时刻：比 createdAt 晚一小时，带微秒。
var changedAt = createdAt.Add(time.Hour)

// inTx 开一个事务执行 fn，成功了就提交。
func inTx(t *testing.T, db *mdb.Manager, fn func(ctx context.Context) error) error {
	t.Helper()
	return idb.Public.Transaction(idb.Public.WithDB(t.Context(), db.MustDefault().DB()), fn)
}

// enabled 在事务里调 Enabled。
func enabled(t *testing.T, db *mdb.Manager, tenantID, accountID uint64) (ok bool) {
	t.Helper()
	require.NoError(t, inTx(t, db, func(ctx context.Context) (err error) {
		ok, err = biz.NewAccountUsecase(data.NewAccountRepo()).Enabled(ctx, tenantID, accountID)
		return err
	}))
	return ok
}

// createExternal 直接往表里插一个租户 tenantID 的外部账号，返回它的 id：现在还没有建外部账号的代码。
func createExternal(t *testing.T, db *mdb.Manager, tenantID uint64) uint64 {
	t.Helper()
	var id uint64
	require.NoError(t, inTx(t, db, func(ctx context.Context) error {
		tx, err := idb.Public.DB(ctx)
		if err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO tenant_account (tenant_id, account_type, login_name, login_name_type, code, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			tenantID, biz.TypeExternal, "buyer", biz.LoginNameCustom, "EXT-1", createdAt, createdAt).Error; err != nil {
			return err
		}
		return tx.Raw("SELECT account_id FROM tenant_account WHERE tenant_id = ? AND code = ?", tenantID, "EXT-1").Scan(&id).Error
	}))
	return id
}

// TestSetStatus 检查停用、启用：改状态和最后修改时间，每停用一次凭证版本加一，别的不动；状态本来就是这个值不算错。
func TestSetStatus(t *testing.T) {
	db := open(t)
	id := mustCreate(t, db, byMobile(1, "13800000000")).ID
	bystander := mustCreate(t, db, byMobile(1, "13900000000")).ID
	now := changedAt.In(time.FixedZone("UTC+8", 8*60*60)).Add(789 * time.Nanosecond) // 存成 UTC、截到微秒

	version := uint32(1)
	for _, status := range []int8{biz.StatusDisabled, biz.StatusDisabled, biz.StatusEnabled, biz.StatusEnabled} {
		require.NoError(t, inTx(t, db, func(ctx context.Context) error {
			return biz.NewAccountUsecase(data.NewAccountRepo()).SetStatus(ctx, 1, id, status, now)
		}))
		row := load(t, db, id)
		assert.Equal(t, status, row.Status)
		if status == biz.StatusDisabled {
			version++
		}
		assert.Equal(t, version, row.CredentialVersion, "only disabling bumps the credential version")
		assert.True(t, changedAt.Equal(row.UpdatedAt), "updated_at is %s, want %s", row.UpdatedAt, changedAt)
		assert.True(t, createdAt.Equal(row.CreatedAt), "created_at is not changed")
		assert.Zero(t, row.IsDel)
		assert.Equal(t, status == biz.StatusEnabled, enabled(t, db, 1, id))
	}
	other := load(t, db, bystander)
	assert.Equal(t, biz.StatusEnabled, other.Status, "another account is not touched")
	assert.Equal(t, uint32(1), other.CredentialVersion, "another account is not touched")
	assert.True(t, createdAt.Equal(other.UpdatedAt), "another account is not touched")
}

// TestDelete 检查软删：is_del 是自己的 id，deleted_at 写删除时间；删完同一个登录名、同一个验证过的号能再建。
func TestDelete(t *testing.T) {
	db := open(t)
	id := mustCreate(t, db, byMobile(1, "13800000000")).ID
	bystander := mustCreate(t, db, byMobile(1, "13900000000")).ID

	require.NoError(t, inTx(t, db, func(ctx context.Context) error {
		return biz.NewAccountUsecase(data.NewAccountRepo()).DeleteAccount(ctx, 1, id, changedAt.In(time.FixedZone("UTC+8", 8*60*60)).Add(789*time.Nanosecond))
	}))
	row := load(t, db, id)
	assert.Equal(t, id, row.IsDel)
	require.NotNil(t, row.DeletedAt)
	assert.True(t, changedAt.Equal(*row.DeletedAt), "deleted_at is %s, want %s", row.DeletedAt, changedAt)
	assert.True(t, changedAt.Equal(row.UpdatedAt), "updated_at is %s, want %s", row.UpdatedAt, changedAt)
	assert.False(t, enabled(t, db, 1, id))
	assert.Zero(t, load(t, db, bystander).IsDel, "another account is not touched")

	again := mustCreate(t, db, byMobile(1, "13800000000"))
	assert.NotEqual(t, id, again.ID)
	assert.True(t, enabled(t, db, 1, again.ID))
}

// TestWritesNotFound 检查没有的账号、别家租户的、删了的、外部账号都改不到：SetStatus、Delete 返回 ErrNotFound，
// 库里那一行不变；Enabled 返回 false。
func TestWritesNotFound(t *testing.T) {
	accounts := biz.NewAccountUsecase(data.NewAccountRepo())
	db := open(t)
	other := mustCreate(t, db, byMobile(2, "13800000000")).ID
	deleted := mustCreate(t, db, byMobile(1, "13900000000")).ID
	require.NoError(t, inTx(t, db, func(ctx context.Context) error {
		return accounts.DeleteAccount(ctx, 1, deleted, changedAt)
	}))
	external := createExternal(t, db, 1)

	for name, id := range map[string]uint64{
		"another tenant": other,
		"deleted":        deleted,
		"external":       external,
		"no such id":     external + 1000,
	} {
		t.Run(name, func(t *testing.T) {
			var before, after stored
			if name != "no such id" {
				before = load(t, db, id)
			}
			later := changedAt.Add(time.Hour)
			require.ErrorIs(t, inTx(t, db, func(ctx context.Context) error {
				return accounts.SetStatus(ctx, 1, id, biz.StatusDisabled, later)
			}), biz.ErrNotFound)
			require.ErrorIs(t, inTx(t, db, func(ctx context.Context) error {
				return accounts.SetStatus(ctx, 1, id, biz.StatusEnabled, later)
			}), biz.ErrNotFound, "even when the status would not change")
			require.ErrorIs(t, inTx(t, db, func(ctx context.Context) error {
				return accounts.DeleteAccount(ctx, 1, id, later)
			}), biz.ErrNotFound)
			assert.False(t, enabled(t, db, 1, id))
			if name != "no such id" {
				after = load(t, db, id)
				assert.Equal(t, before, after, "the row is not touched")
			}
		})
	}
}

// TestWritesRollback 检查停用、删除都在调用方的事务里：事务回滚后账号还是原来的样子。
func TestWritesRollback(t *testing.T) {
	accounts := biz.NewAccountUsecase(data.NewAccountRepo())
	db := open(t)
	id := mustCreate(t, db, byMobile(1, "13800000000")).ID
	errAbort := errors.New("abort")

	err := inTx(t, db, func(ctx context.Context) error {
		if err := accounts.SetStatus(ctx, 1, id, biz.StatusDisabled, changedAt); err != nil {
			return err
		}
		ok, err := accounts.Enabled(ctx, 1, id)
		if err != nil {
			return err
		}
		assert.False(t, ok, "seen inside the transaction")
		if err := accounts.DeleteAccount(ctx, 1, id, changedAt); err != nil {
			return err
		}
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	row := load(t, db, id)
	assert.Equal(t, biz.StatusEnabled, row.Status)
	assert.Zero(t, row.IsDel)
	assert.True(t, enabled(t, db, 1, id))
}

// TestWritesStorageErrors 检查库出错时（这里是表没了）返回库的错误：不当成找不到，Enabled 也不当成不能用。
func TestWritesStorageErrors(t *testing.T) {
	accounts := biz.NewAccountUsecase(data.NewAccountRepo())
	db := open(t)
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Exec("DROP TABLE tenant_account").Error)

	for name, fn := range map[string]func(ctx context.Context) error{
		"SetStatus": func(ctx context.Context) error {
			return accounts.SetStatus(ctx, 1, 1, biz.StatusDisabled, changedAt)
		},
		"Delete": func(ctx context.Context) error {
			return accounts.DeleteAccount(ctx, 1, 1, changedAt)
		},
		"Enabled": func(ctx context.Context) error {
			_, err := accounts.Enabled(ctx, 1, 1)
			return err
		},
	} {
		err := inTx(t, db, fn)
		require.Error(t, err, name)
		assert.NotErrorIs(t, err, biz.ErrNotFound, name)
	}
}

// TestMissingDatabase 检查漏传公共库上下文时直接返回错误。
func TestMissingDatabase(t *testing.T) {
	accounts := biz.NewAccountUsecase(data.NewAccountRepo())
	ctx := t.Context()
	_, err := accounts.CreateInternal(ctx, byName(1, "wang"))
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, err = accounts.Enabled(ctx, 1, 1)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	require.ErrorIs(t, accounts.SetStatus(ctx, 1, 1, biz.StatusDisabled, changedAt), mdb.ErrDatabaseNotFound)
	require.ErrorIs(t, accounts.DeleteAccount(ctx, 1, 1, changedAt), mdb.ErrDatabaseNotFound)
}
