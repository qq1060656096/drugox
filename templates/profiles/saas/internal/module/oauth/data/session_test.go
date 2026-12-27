package data_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/data"
)

// sessionIssuedAt 是测试里发 refresh token 的时刻，精确到微秒。
var sessionIssuedAt = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// open 建好公共库、放三个租户，返回公共库和带数据库管理器的 ctx。
func open(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	db := dbs.MustDefault()
	return db, iscope.WithManager(t.Context(), dbs)
}

// sessionToken 返回一张还没保存的 refresh token：租户 tenantID 的账号 accountID 的，没用过、没作废。
// n 不同哈希就不同；每张自成一条链。
func sessionToken(n int, tenantID, accountID uint64) *biz.RefreshToken {
	return &biz.RefreshToken{
		TokenHash: fmt.Sprintf("%064d", n),
		TenantID:  tenantID,
		AccountID: accountID,
		ChainID:   ulid.Make().String(),
		ExpiresAt: sessionIssuedAt.Add(30 * 24 * time.Hour),
		CreatedAt: sessionIssuedAt,
	}
}

// saveSession 保存 token，返回填上 ID 的那条。
func saveSession(t *testing.T, ctx context.Context, token *biz.RefreshToken) *biz.RefreshToken {
	t.Helper()
	var saved *biz.RefreshToken
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		saved, err = data.NewRefreshTokenRepo().Save(ctx, token)
		return err
	})
	require.NoError(t, err)
	return saved
}

// revoke 开一个事务作废账号的 refresh token，成功了就提交。
func revoke(ctx context.Context, tenantID, accountID uint64, now time.Time) error {
	return iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		return biz.NewSessionUsecase(data.NewSessionRepo()).RevokeAccount(ctx, tenantID, accountID, now)
	})
}

// revokedAt 返回 id 那一行的作废时间，没作废时是 nil。
func revokedAt(t *testing.T, db *gorm.DB, id uint64) *time.Time {
	t.Helper()
	var row struct{ RevokedAt *time.Time }
	require.NoError(t, db.Table("tenant_refresh_token").Where("refresh_token_id = ?", id).Take(&row).Error)
	return row.RevokedAt
}

// sameSessionTime 要求 got 有值，而且和 want 是同一个时刻：各种数据库读回来的时区不一样，不能直接比。
func sameSessionTime(t *testing.T, want time.Time, got *time.Time, what string) {
	t.Helper()
	require.NotNil(t, got, what)
	assert.True(t, want.Equal(*got), "%s: revoked_at is %s, want %s", what, got, want)
}

// TestRevokeAccount 检查只作废这一个账号的：用过的、没用过的都作废；早就作废的不动；同一家别的账号、
// 别家租户的不受影响。
func TestRevokeAccount(t *testing.T) {
	db, ctx := open(t)
	usedAt, earlier := sessionIssuedAt.Add(time.Hour), sessionIssuedAt.Add(2*time.Hour)
	unused := saveSession(t, ctx, sessionToken(1, 1, 1001))
	in := sessionToken(2, 1, 1001)
	in.UsedAt = &usedAt
	used := saveSession(t, ctx, in)
	in = sessionToken(3, 1, 1001)
	in.RevokedAt = &earlier
	revoked := saveSession(t, ctx, in)
	otherAccount := saveSession(t, ctx, sessionToken(4, 1, 1002))
	otherTenant := saveSession(t, ctx, sessionToken(5, 2, 1001))

	now := sessionIssuedAt.Add(3 * time.Hour)
	// 传进去的时间带时区和纳秒：存成 UTC、截到微秒
	require.NoError(t, revoke(ctx, 1, 1001, now.In(time.FixedZone("UTC+8", 8*60*60)).Add(789*time.Nanosecond)))

	sameSessionTime(t, now, revokedAt(t, db, unused.ID), "unused")
	sameSessionTime(t, now, revokedAt(t, db, used.ID), "used")
	sameSessionTime(t, earlier, revokedAt(t, db, revoked.ID), "revoked before")
	assert.Nil(t, revokedAt(t, db, otherAccount.ID), "another account of the tenant")
	assert.Nil(t, revokedAt(t, db, otherTenant.ID), "the same account id in another tenant")
}

// TestRevokeAccountNothing 检查账号一张 refresh token 都没有、或者已经都作废时不算错。
func TestRevokeAccountNothing(t *testing.T) {
	db, ctx := open(t)
	bystander := saveSession(t, ctx, sessionToken(1, 1, 1002))
	require.NoError(t, revoke(ctx, 1, 1001, sessionIssuedAt))
	require.NoError(t, revoke(ctx, 1, 1002, sessionIssuedAt))
	require.NoError(t, revoke(ctx, 1, 1002, sessionIssuedAt.Add(time.Hour)), "again")
	sameSessionTime(t, sessionIssuedAt, revokedAt(t, db, bystander.ID), "the first revocation")
}

// TestRevokeAccountRollback 检查它在调用方的事务里：事务回滚后什么都没作废。
func TestRevokeAccountRollback(t *testing.T) {
	db, ctx := open(t)
	token := saveSession(t, ctx, sessionToken(1, 1, 1001))
	errAbort := errors.New("abort")

	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		if err := biz.NewSessionUsecase(data.NewSessionRepo()).RevokeAccount(ctx, 1, 1001, sessionIssuedAt); err != nil {
			return err
		}
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	assert.Nil(t, revokedAt(t, db, token.ID))
}

// TestRevokeAccountWhileRotating 检查作废的同时正好有请求在续期：不管谁先谁后，结束后这个账号没有还能用的。
func TestRevokeAccountWhileRotating(t *testing.T) {
	db, ctx := open(t)
	now := sessionIssuedAt.Add(time.Hour)
	for i := range 10 {
		account := uint64(1001 + i)
		old := saveSession(t, ctx, sessionToken(2*i, 1, account))

		var rotateErr, revokeErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			rotateErr = iscope.Public.Transaction(ctx, func(ctx context.Context) error {
				_, err := data.NewRefreshTokenRepo().Rotate(ctx, old.ID, now, 10*time.Second, sessionToken(2*i+1, 1, account))
				return err
			})
		})
		wg.Go(func() { revokeErr = revoke(ctx, 1, account, now) })
		wg.Wait()
		require.NoError(t, revokeErr)
		if rotateErr != nil {
			require.ErrorIs(t, rotateErr, biz.ErrStale)
		}

		var alive int64
		require.NoError(t, db.Raw("SELECT COUNT(*) FROM tenant_refresh_token WHERE account_id = ? AND revoked_at IS NULL", account).Scan(&alive).Error)
		assert.Zero(t, alive, "round %d", i)
	}
}

// TestRevokeAccountStorageError 检查库出错时（这里是表没了）返回库的错误。
func TestRevokeAccountStorageError(t *testing.T) {
	db, ctx := open(t)
	require.NoError(t, db.Exec("DROP TABLE tenant_refresh_token").Error)
	require.Error(t, revoke(ctx, 1, 1001, sessionIssuedAt))
}

// TestMissingScope 检查漏传公共库作用域时直接返回错误。
func TestMissingScope(t *testing.T) {
	ctx := t.Context()
	require.ErrorIs(t, biz.NewSessionUsecase(data.NewSessionRepo()).RevokeAccount(ctx, 1, 1, sessionIssuedAt), iscope.ErrScopeNotFound)
}
