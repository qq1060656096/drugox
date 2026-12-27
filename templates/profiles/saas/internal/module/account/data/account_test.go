package data

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/txn"
)

// createdAt 是测试里建账号用的时刻：写死成一个过去的时刻，带微秒，读回来能直接比。
var createdAt = time.Date(2026, 1, 1, 8, 30, 15, 123456000, time.UTC)

// mobile 是测试里最常用的登录名。
const mobile = "13800000000"

// fixture 是一个测试的公共库，和建在它上面的 AccountUsecase。
type fixture struct {
	dbs *mdb.Manager
	uc  *biz.AccountUsecase
}

// newFixture 建好公共库、放三个租户，在上面组装仓储和 AccountUsecase。
func newFixture(t *testing.T) fixture {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return fixture{dbs: dbs, uc: biz.NewAccountUsecase(NewAccountRepo())}
}

// create 在一个事务里给租户 tenantID 建一个内部账号，登录名是 loginName，密码的哈希是 hash-of-<登录名>。
func (f fixture) create(t *testing.T, tenantID uint64, loginName string) *txn.Created {
	t.Helper()
	var created *txn.Created
	require.NoError(t, iscope.Public.Transaction(iscope.WithManager(t.Context(), f.dbs), func(ctx context.Context) (err error) {
		created, err = txn.CreateInternal(ctx, txn.NewAccount{
			TenantID:      tenantID,
			LoginName:     loginName,
			LoginNameType: biz.LoginNameMobile,
			PasswordHash:  "hash-of-" + loginName,
			Now:           createdAt,
		})
		return err
	}))
	return created
}

// createExternal 直接往表里插一个租户 tenantID 的外部账号，没有密码（password_hash 是 NULL）：现在还没有建外部账号的代码。
func (f fixture) createExternal(t *testing.T, tenantID uint64, loginName, code string) {
	t.Helper()
	f.exec(t, "INSERT INTO tenant_account (tenant_id, account_type, login_name, login_name_type, code, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		tenantID, biz.TypeExternal, loginName, biz.LoginNameMobile, code, createdAt, createdAt)
}

// markDeleted 直接改库把账号 id 标成已删，写法和表上的约定一样：is_del 写自己的 id，和 deleted_at 一起改。
func (f fixture) markDeleted(t *testing.T, id uint64) {
	t.Helper()
	f.exec(t, "UPDATE tenant_account SET is_del = account_id, deleted_at = ? WHERE account_id = ?", createdAt.Add(time.Hour), id)
}

// exec 直接在库上执行一条语句，要正好动到一行。
func (f fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	res := f.dbs.MustDefault().WithContext(t.Context()).Exec(query, args...)
	require.NoError(t, res.Error)
	assert.EqualValues(t, 1, res.RowsAffected, query)
}

// TestFind 检查按登录名、按 id 找到的是同一个账号，每一项都对；没有的登录名、没有的 id 返回 ErrNotFound。
func TestFind(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		created := f.create(t, 1, mobile)

		byName, err := f.uc.FindForLogin(ctx, mobile)
		require.NoError(t, err)
		byID, err := f.uc.GetAccount(ctx, created.ID)
		require.NoError(t, err)
		for how, got := range map[string]*biz.Account{"by login name": byName, "by id": byID} {
			assert.True(t, createdAt.Equal(got.CreatedAt), "%s: created_at is %s, want %s", how, got.CreatedAt, createdAt)
			assert.True(t, createdAt.Equal(got.UpdatedAt), "%s: updated_at is %s, want %s", how, got.UpdatedAt, createdAt)
			assert.Equal(t, &biz.Account{
				ID:                created.ID,
				TenantID:          1,
				Type:              biz.TypeInternal,
				LoginName:         mobile,
				LoginNameType:     biz.LoginNameMobile,
				Code:              "00000001",
				PasswordHash:      "hash-of-" + mobile,
				Status:            biz.StatusEnabled,
				CredentialVersion: 1,
				CreatedAt:         got.CreatedAt, // 上面比过了，各种数据库读回来的时区不一样
				UpdatedAt:         got.UpdatedAt,
			}, got, how)
		}

		_, err = f.uc.FindForLogin(ctx, "13900000000")
		require.ErrorIs(t, err, biz.ErrNotFound)
		_, err = f.uc.GetAccount(ctx, created.ID+1000)
		require.ErrorIs(t, err, biz.ErrNotFound)
	})
}

// TestFindTenants 检查租户之间互相看不到：别家的账号按登录名、按 id 都找不到；两家用同一个登录名时各找到各的。
func TestFindTenants(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx1, ctx2 := mtenant.WithID(base, "1"), mtenant.WithID(base, "2")
		second := f.create(t, 2, mobile)

		_, err := f.uc.FindForLogin(ctx1, mobile)
		require.ErrorIs(t, err, biz.ErrNotFound, "the login name of another tenant")
		_, err = f.uc.GetAccount(ctx1, second.ID)
		require.ErrorIs(t, err, biz.ErrNotFound, "the id of another tenant's account")

		first := f.create(t, 1, mobile)
		require.NotEqual(t, first.ID, second.ID)
		got, err := f.uc.FindForLogin(ctx1, mobile)
		require.NoError(t, err)
		assert.Equal(t, [2]uint64{1, first.ID}, [2]uint64{got.TenantID, got.ID}, "tenant 1 finds its own account")
		got, err = f.uc.FindForLogin(ctx2, mobile)
		require.NoError(t, err)
		assert.Equal(t, [2]uint64{2, second.ID}, [2]uint64{got.TenantID, got.ID}, "tenant 2 finds its own account")
		_, err = f.uc.GetAccount(ctx2, first.ID)
		require.ErrorIs(t, err, biz.ErrNotFound)
	})
}

// TestFindLoginNameCase 检查大小写不同的登录名是同一个：建的时候、找的时候怎么写都能找到，存的是小写。
func TestFindLoginNameCase(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		created := f.create(t, 1, "Wang@Example.com")
		for _, loginName := range []string{"wang@example.com", "Wang@Example.com", "WANG@EXAMPLE.COM"} {
			got, err := f.uc.FindForLogin(ctx, loginName)
			require.NoError(t, err, loginName)
			assert.Equal(t, created.ID, got.ID, loginName)
			assert.Equal(t, "wang@example.com", got.LoginName, "stored in lower case")
		}
	})
}

// TestFindForLoginInternalOnly 检查登录只在内部账号里找：只有外部账号用这个登录名时找不到，
// 内部、外部账号都用它时拿到内部的。
func TestFindForLoginInternalOnly(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		f.createExternal(t, 1, mobile, "EXT-1")
		_, err := f.uc.FindForLogin(ctx, mobile)
		require.ErrorIs(t, err, biz.ErrNotFound, "only an external account has this login name")

		// 外部账号确实在库里；它没有密码，库里是 NULL，读出来是空串
		external, err := NewAccountRepo().FindByLoginName(ctx, biz.TypeExternal, mobile)
		require.NoError(t, err)
		assert.Equal(t, "EXT-1", external.Code)
		assert.Empty(t, external.PasswordHash)

		created := f.create(t, 1, mobile)
		got, err := f.uc.FindForLogin(ctx, mobile)
		require.NoError(t, err)
		assert.Equal(t, created.ID, got.ID)
		assert.Equal(t, biz.TypeInternal, got.Type)
	})
}

// TestFindDisabled 检查停用的账号原样返回，由调用方判断。
func TestFindDisabled(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		created := f.create(t, 1, mobile)
		f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", biz.StatusDisabled, created.ID)

		got, err := f.uc.FindForLogin(ctx, mobile)
		require.NoError(t, err)
		assert.Equal(t, biz.StatusDisabled, got.Status)
		got, err = f.uc.GetAccount(ctx, created.ID)
		require.NoError(t, err)
		assert.Equal(t, biz.StatusDisabled, got.Status)
	})
}

// TestFindDeleted 检查删了的账号按登录名、按 id 都找不到；它的登录名能再用，编号不再发给别人。
func TestFindDeleted(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		deleted := f.create(t, 1, mobile)
		f.markDeleted(t, deleted.ID)

		_, err := f.uc.FindForLogin(ctx, mobile)
		require.ErrorIs(t, err, biz.ErrNotFound)
		_, err = f.uc.GetAccount(ctx, deleted.ID)
		require.ErrorIs(t, err, biz.ErrNotFound)

		created := f.create(t, 1, mobile)
		got, err := f.uc.FindForLogin(ctx, mobile)
		require.NoError(t, err)
		assert.Equal(t, created.ID, got.ID)
		assert.NotEqual(t, deleted.ID, got.ID)
		assert.Equal(t, "00000002", got.Code)
	})
}

// TestListAccounts 检查按一批 id 找：按 id 从小到大排，停用的也在；别家租户的、删了的、没有的不在结果里。
func TestListAccounts(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		first := f.create(t, 1, "13800000001")
		second := f.create(t, 1, "13800000002")
		deleted := f.create(t, 1, "13800000003")
		other := f.create(t, 2, "13800000004")
		f.create(t, 1, "13800000005") // 没要它
		f.markDeleted(t, deleted.ID)
		f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", biz.StatusDisabled, second.ID)

		got, err := f.uc.ListAccounts(ctx, []uint64{second.ID, other.ID, deleted.ID, first.ID, other.ID + 1000, first.ID})
		require.NoError(t, err)
		require.Len(t, got, 2)
		for i, id := range []uint64{first.ID, second.ID} {
			want, err := f.uc.GetAccount(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, want, got[i])
		}
		assert.Equal(t, biz.StatusDisabled, got[1].Status)

		got, err = f.uc.ListAccounts(ctx, []uint64{other.ID, deleted.ID})
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

// TestFindUnknownTenant 检查 ctx 里没有租户、租户不是正整数时返回 idb.ErrUnknownTenant，不会当成找不到。
func TestFindUnknownTenant(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		created := f.create(t, 1, mobile)
		noTenant, notNumber := base, mtenant.WithID(base, "a")

		_, err := f.uc.FindForLogin(noTenant, mobile)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		assert.NotErrorIs(t, err, biz.ErrNotFound)
		_, err = f.uc.GetAccount(noTenant, created.ID)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = f.uc.FindForLogin(notNumber, mobile)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = f.uc.GetAccount(notNumber, created.ID)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = f.uc.ListAccounts(noTenant, []uint64{created.ID})
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = f.uc.ListAccounts(notNumber, []uint64{created.ID})
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
	})
}
