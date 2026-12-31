package data_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/data"
)

// grace 是测试里传给 Rotate 的宽限期。
const grace = 10 * time.Second

// issuedAt 是测试里发 refresh token 的时刻，精确到微秒：各种数据库的时间列都存得下。
var issuedAt = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// row 是测试里从表 tenant_refresh_token 读回来的一行。列名在这里另写一遍，不用仓储里的 record：
// 那边把值写错了列，这里能查出来。
type row struct {
	RefreshTokenID uint64
	TokenHash      string
	TenantID       uint64
	AccountID      uint64
	ChainID        string
	ExpiresAt      time.Time
	UsedAt         *time.Time
	ReuseCount     int
	RevokedAt      *time.Time
	CreatedAt      time.Time
}

// hashN 返回一个 64 个字符的假哈希，n 不同哈希就不同。
func hashN(n int) string { return fmt.Sprintf("%064d", n) }

// newToken 返回链 chainID 上一张还没保存的 refresh token，哈希是 hashN(n)：租户 7 的账号 1001 的，
// 没用过、没作废，issuedAt 发出，30 天后过期。
func newToken(n int, chainID string) *biz.RefreshToken {
	return &biz.RefreshToken{
		TokenHash: hashN(n),
		TenantID:  7,
		AccountID: 1001,
		ChainID:   chainID,
		ExpiresAt: issuedAt.Add(30 * 24 * time.Hour),
		CreatedAt: issuedAt,
	}
}

// save 保存 token，返回填上 ID 的那条。
func save(t *testing.T, ctx context.Context, repo biz.RefreshTokenRepo, token *biz.RefreshToken) *biz.RefreshToken {
	t.Helper()
	saved, err := repo.Save(ctx, token)
	require.NoError(t, err)
	require.NotZero(t, saved.ID)
	return saved
}

// load 直接从表里读 id 那一行，读不到就让测试失败。
func load(t *testing.T, db *gorm.DB, id uint64) row {
	t.Helper()
	var got row
	require.NoError(t, db.Table("tenant_refresh_token").Where("refresh_token_id = ?", id).Take(&got).Error)
	return got
}

// count 返回表里一共有几行。
func count(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM tenant_refresh_token").Scan(&n).Error)
	return n
}

// sameTime 要求 got 有值，而且和 want 是同一个时刻：各种数据库读回来的时区不一样，不能直接比。
func sameTime(t *testing.T, want time.Time, got *time.Time, column string) {
	t.Helper()
	require.NotNil(t, got, column)
	assert.True(t, want.Equal(*got), "%s is %s, want %s", column, got, want)
}

// TestRefreshTokenRepoSaveAndFind 在临时库上执行项目的实际迁移，检查存一张 refresh token：库里那一行每一列都对，
// 链的编号存的是 ULID 的 26 个字符；按哈希找回来和存进去的一样；找不到时返回 biz.ErrNotFound。
func TestRefreshTokenRepoSaveAndFind(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		chain := ulid.Make().String()
		require.Len(t, chain, 26)

		in := newToken(1, chain)
		saved := save(t, ctx, repo, in)
		assert.Zero(t, in.ID, "the caller's token is not changed")

		got := load(t, db, saved.ID)
		assert.Equal(t, hashN(1), got.TokenHash)
		assert.EqualValues(t, 7, got.TenantID)
		assert.EqualValues(t, 1001, got.AccountID)
		assert.Equal(t, chain, got.ChainID, "chain_id holds the 26 characters of the ULID")
		sameTime(t, in.ExpiresAt, &got.ExpiresAt, "expires_at")
		sameTime(t, issuedAt, &got.CreatedAt, "created_at")
		assert.Nil(t, got.UsedAt, "used_at is NULL")
		assert.Zero(t, got.ReuseCount)
		assert.Nil(t, got.RevokedAt, "revoked_at is NULL")

		found, err := repo.FindByHash(ctx, hashN(1))
		require.NoError(t, err)
		assert.Equal(t, saved.ID, found.ID)
		assert.Equal(t, hashN(1), found.TokenHash)
		assert.EqualValues(t, 7, found.TenantID)
		assert.EqualValues(t, 1001, found.AccountID)
		assert.Equal(t, chain, found.ChainID)
		sameTime(t, in.ExpiresAt, &found.ExpiresAt, "ExpiresAt")
		sameTime(t, issuedAt, &found.CreatedAt, "CreatedAt")
		assert.Nil(t, found.UsedAt)
		assert.Nil(t, found.RevokedAt)

		// 用过、作废的时间也能存、能读
		usedAt, revokedAt := issuedAt.Add(time.Hour), issuedAt.Add(2*time.Hour)
		dead := newToken(2, chain)
		dead.UsedAt, dead.RevokedAt = &usedAt, &revokedAt
		deadID := save(t, ctx, repo, dead).ID
		assert.NotEqual(t, saved.ID, deadID)
		found, err = repo.FindByHash(ctx, hashN(2))
		require.NoError(t, err)
		assert.Equal(t, deadID, found.ID)
		sameTime(t, usedAt, found.UsedAt, "UsedAt")
		sameTime(t, revokedAt, found.RevokedAt, "RevokedAt")

		_, err = repo.FindByHash(ctx, hashN(3))
		require.ErrorIs(t, err, biz.ErrNotFound)
		assert.EqualValues(t, 2, count(t, db))
	})
}

// TestRefreshTokenRepoRotate 检查续期时的那一步：把旧的标成用过、存下新的；旧的用过而且过了宽限期、已经作废、
// 根本没有这一张时返回 biz.ErrStale，什么都不存。
func TestRefreshTokenRepoRotate(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		chain := ulid.Make().String()
		old := save(t, ctx, repo, newToken(1, chain))

		usedAt := issuedAt.Add(time.Hour)
		in := newToken(2, chain)
		next, err := rotate(ctx, repo, old.ID, usedAt, grace, in)
		require.NoError(t, err)
		assert.Zero(t, in.ID, "the caller's token is not changed")
		require.NotZero(t, next.ID)
		assert.NotEqual(t, old.ID, next.ID)

		got := load(t, db, old.ID)
		sameTime(t, usedAt, got.UsedAt, "used_at of the old one")
		assert.Nil(t, got.RevokedAt, "using it does not revoke it")
		assert.Zero(t, got.ReuseCount, "the first use is not a reuse")
		found, err := repo.FindByHash(ctx, hashN(2))
		require.NoError(t, err)
		assert.Equal(t, next.ID, found.ID)
		assert.Equal(t, chain, found.ChainID)
		assert.Nil(t, found.UsedAt)
		assert.Nil(t, found.RevokedAt)

		// 用过的过了宽限期再拿来换，正好到也算过：ErrStale，新的没存，原来用掉的时间也没变
		again, err := rotate(ctx, repo, old.ID, usedAt.Add(grace), grace, newToken(3, chain))
		require.ErrorIs(t, err, biz.ErrStale)
		assert.Nil(t, again)
		_, err = repo.FindByHash(ctx, hashN(3))
		require.ErrorIs(t, err, biz.ErrNotFound, "nothing is saved when the old one is stale")
		sameTime(t, usedAt, load(t, db, old.ID).UsedAt, "used_at is not overwritten")
		assert.Zero(t, load(t, db, old.ID).ReuseCount)

		// 没用过但是作废了的：也不能换，used_at 还是空
		require.NoError(t, repo.RevokeChain(ctx, chain, usedAt))
		_, err = rotate(ctx, repo, next.ID, usedAt.Add(time.Hour), grace, newToken(4, chain))
		require.ErrorIs(t, err, biz.ErrStale)
		assert.Nil(t, load(t, db, next.ID).UsedAt)

		// 根本没有这一张
		_, err = rotate(ctx, repo, next.ID+100, usedAt, grace, newToken(5, chain))
		require.ErrorIs(t, err, biz.ErrStale)
		assert.EqualValues(t, 2, count(t, db))
	})
}

// TestRefreshTokenRepoRotateReuse 检查宽限期里用过的还能再换，换几次都行：每次都存下一张新的，都能用；
// 第一次用掉的时间不变，所以宽限期不会越用越长；作废以后就不能换了。
func TestRefreshTokenRepoRotateReuse(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		chain := ulid.Make().String()
		old := save(t, ctx, repo, newToken(0, chain))

		usedAt := issuedAt.Add(time.Hour)
		for i, at := range []time.Time{usedAt, usedAt, usedAt.Add(grace - time.Microsecond)} {
			next, err := rotate(ctx, repo, old.ID, at, grace, newToken(i+1, chain))
			require.NoError(t, err, "use %d", i+1)
			got := load(t, db, next.ID)
			assert.Equal(t, chain, got.ChainID)
			assert.Nil(t, got.UsedAt)
			assert.Nil(t, got.RevokedAt)
			sameTime(t, usedAt, load(t, db, old.ID).UsedAt, "used_at is the first use")
			assert.Equal(t, i, load(t, db, old.ID).ReuseCount)
		}
		assert.EqualValues(t, 4, count(t, db))

		require.NoError(t, repo.RevokeChain(ctx, chain, usedAt))
		_, err = rotate(ctx, repo, old.ID, usedAt, grace, newToken(4, chain))
		require.ErrorIs(t, err, biz.ErrStale, "revoked")
		assert.Equal(t, 2, load(t, db, old.ID).ReuseCount)
		assert.EqualValues(t, 4, count(t, db))
	})
}

// TestRefreshTokenRepoRotateConcurrently 检查好几个请求同时拿同一张没用过的去换：有宽限期时都成功，各存一张新的；
// 没有宽限期时正好一个成功，别的都是 biz.ErrStale，库里只多出一行。
func TestRefreshTokenRepoRotateConcurrently(t *testing.T) {
	t.Run("within the grace", func(t *testing.T) {
		won, saved := rotateConcurrently(t, grace)
		assert.Equal(t, 8, won)
		assert.EqualValues(t, 9, saved, "the old one and eight new tokens")
	})
	t.Run("no grace", func(t *testing.T) {
		won, saved := rotateConcurrently(t, 0)
		assert.Equal(t, 1, won, "exactly one wins")
		assert.EqualValues(t, 2, saved, "the old one and the one new token")
	})
}

// rotateConcurrently 让 8 个请求在同一时刻拿同一张没用过的去换，返回几个成功、最后库里有几行；没成功的只能是 biz.ErrStale。
func rotateConcurrently(t *testing.T, grace time.Duration) (won int, saved int64) {
	t.Helper()
	dbs, db := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	chain := ulid.Make().String()
	var old *biz.RefreshToken
	idbtest.Public(t, dbs, func(ctx context.Context) {
		old = save(t, ctx, repo, newToken(0, chain))
	})
	errs := make([]error, 8)
	request := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB()) // 并发请求共享根句柄
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = rotate(request, repo, old.ID, issuedAt.Add(time.Hour), grace, newToken(i+1, chain))
		})
	}
	wg.Wait()

	for _, err := range errs {
		if err == nil {
			won++
			continue
		}
		require.ErrorIs(t, err, biz.ErrStale)
	}
	return won, count(t, db)
}

// TestRefreshTokenRepoRotateRollsBack 检查续期时新的那一张存不进去（哈希和已有的重复），整个事务回滚：
// 旧的那张还是没用过，能再续。
func TestRefreshTokenRepoRotateRollsBack(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		chain := ulid.Make().String()
		old := save(t, ctx, repo, newToken(1, chain))

		next, err := rotate(ctx, repo, old.ID, issuedAt.Add(time.Hour), grace, newToken(1, chain))
		require.Error(t, err)
		assert.NotErrorIs(t, err, biz.ErrStale)
		assert.Nil(t, next)
		assert.Nil(t, load(t, db, old.ID).UsedAt, "the old one is not used")
		assert.EqualValues(t, 1, count(t, db))

		_, err = rotate(ctx, repo, old.ID, issuedAt.Add(time.Hour), grace, newToken(2, chain))
		require.NoError(t, err)
	})
}

// TestRefreshTokenRepoRevokeChain 检查作废一条链：链上没作废的都作废，用过的、没用过的一起；早就作废的不动；别的链不受影响。
func TestRefreshTokenRepoRevokeChain(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		chain, otherChain := ulid.Make().String(), ulid.Make().String()
		require.NotEqual(t, chain, otherChain)

		usedAt, earlier := issuedAt.Add(time.Hour), issuedAt.Add(2*time.Hour)
		in := newToken(1, chain)
		in.UsedAt = &usedAt
		used := save(t, ctx, repo, in)
		unused := save(t, ctx, repo, newToken(2, chain))
		in = newToken(3, chain)
		in.RevokedAt = &earlier
		revoked := save(t, ctx, repo, in)
		bystander := save(t, ctx, repo, newToken(4, otherChain))

		now := issuedAt.Add(3 * time.Hour)
		require.NoError(t, repo.RevokeChain(ctx, chain, now))

		sameTime(t, now, load(t, db, used.ID).RevokedAt, "revoked_at of the used one")
		sameTime(t, now, load(t, db, unused.ID).RevokedAt, "revoked_at of the unused one")
		sameTime(t, usedAt, load(t, db, used.ID).UsedAt, "used_at is kept")
		assert.Nil(t, load(t, db, unused.ID).UsedAt)
		sameTime(t, earlier, load(t, db, revoked.ID).RevokedAt, "revoked_at of the one revoked before is kept")
		assert.Nil(t, load(t, db, bystander.ID).RevokedAt, "the other chain is not touched")

		found, err := repo.FindByHash(ctx, hashN(2))
		require.NoError(t, err)
		sameTime(t, now, found.RevokedAt, "RevokedAt")

		require.NoError(t, repo.RevokeChain(ctx, ulid.Make().String(), now), "a chain without tokens")
		assert.Nil(t, load(t, db, bystander.ID).RevokedAt)
	})
}

// TestRefreshTokenRepoRevokeWhileRotating 检查作废一条链的同时正好有人在这条链上续期：不管谁先谁后，
// 结束后这条链上没有还能用的。拿没用过的续期、拿宽限期里用过的续期都一样。
func TestRefreshTokenRepoRevokeWhileRotating(t *testing.T) {
	t.Run("unused", func(t *testing.T) { revokeWhileRotating(t, false) })
	t.Run("used within the grace", func(t *testing.T) { revokeWhileRotating(t, true) })
}

// revokeWhileRotating 做 10 轮：每轮新开一条链，同时续期和作废，检查链上没有还能用的。used 为 true 时拿来续期的那张已经用过一次。
func revokeWhileRotating(t *testing.T, used bool) {
	t.Helper()
	dbs, db := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	request := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB()) // 续期事务和作废操作分别取会话
	now := issuedAt.Add(time.Hour)
	for i := range 10 {
		chain := ulid.Make().String()
		var old *biz.RefreshToken
		idbtest.Public(t, dbs, func(ctx context.Context) {
			old = save(t, ctx, repo, newToken(3*i, chain))
		})
		if used {
			_, err := rotate(request, repo, old.ID, now, grace, newToken(3*i+2, chain))
			require.NoError(t, err)
		}
		var rotateErr, revokeErr error
		var wg sync.WaitGroup
		wg.Go(func() { _, rotateErr = rotate(request, repo, old.ID, now, grace, newToken(3*i+1, chain)) })
		wg.Go(func() {
			ctx := request
			revokeErr = repo.RevokeChain(ctx, chain, now)
		})
		wg.Wait()
		require.NoError(t, revokeErr)
		if rotateErr != nil {
			require.ErrorIs(t, rotateErr, biz.ErrStale)
		}

		var alive int64
		require.NoError(t, db.Raw("SELECT COUNT(*) FROM tenant_refresh_token WHERE chain_id = ? AND revoked_at IS NULL", chain).Scan(&alive).Error)
		assert.Zero(t, alive, "round %d", i)
	}
}

// TestRefreshTokenRepoStorageErrors 检查库出错时（这里是表没了）每个方法都返回库的错误：不当成找不到、已经用过。
func TestRefreshTokenRepoStorageErrors(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		require.NoError(t, db.Exec("DROP TABLE tenant_refresh_token").Error)
		chain := ulid.Make().String()

		saved, saveErr := repo.Save(ctx, newToken(1, chain))
		assert.Nil(t, saved)
		found, findErr := repo.FindByHash(ctx, hashN(1))
		assert.Nil(t, found)
		next, rotateErr := rotate(ctx, repo, 1, issuedAt, grace, newToken(2, chain))
		assert.Nil(t, next)
		for name, err := range map[string]error{
			"Save": saveErr, "FindByHash": findErr, "Rotate": rotateErr, "RevokeChain": repo.RevokeChain(ctx, chain, issuedAt),
		} {
			require.Error(t, err, name)
			assert.NotErrorIs(t, err, biz.ErrNotFound, name)
			assert.NotErrorIs(t, err, biz.ErrStale, name)
		}
	})
}

// rotate 单独开一个事务，旧凭证标为已用和保存新凭证必须一起提交。
func rotate(ctx context.Context, repo biz.RefreshTokenRepo, oldID uint64, at time.Time, grace time.Duration, next *biz.RefreshToken) (*biz.RefreshToken, error) {
	var saved *biz.RefreshToken
	err := idb.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		saved, err = repo.Rotate(ctx, oldID, at, grace, next)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// TestRefreshTokenRepoSaveRollback 检查单条插入仍受外层事务约束。
func TestRefreshTokenRepoSaveRollback(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := data.NewRefreshTokenRepo()
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		before := count(t, db)
		stop := fmt.Errorf("roll back token insert")
		err = idb.Public.Transaction(ctx, func(txCtx context.Context) error {
			token, err := repo.Save(txCtx, newToken(1, ulid.Make().String()))
			if err != nil {
				return err
			}
			if token.ID == 0 {
				return fmt.Errorf("missing inserted token ID")
			}
			return stop
		})
		require.ErrorIs(t, err, stop)
		require.Equal(t, before, count(t, db))
	})
}
