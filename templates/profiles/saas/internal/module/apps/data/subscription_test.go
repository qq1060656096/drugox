package data

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
)

// subscription 返回一条开通应用 appID 的新记录，不到期。
func subscription(appID uint64) *biz.Subscription {
	return &biz.Subscription{AppID: appID, Status: biz.SubscriptionEnabled, CreatedAt: start, UpdatedAt: start}
}

// TestSubscriptionRepo 验证开通记录的读写：到期时间能写能清，一家租户的一个应用只有一条。
func TestSubscriptionRepo(t *testing.T) {
	repo := NewSubscriptionRepo()
	idbtest.Public(t, open(t), func(base context.Context) {
		ctx := mtenant.WithID(base, "1")

		items, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Empty(t, items)

		first, err := repo.Save(ctx, subscription(5))
		require.NoError(t, err)
		require.NotZero(t, first.ID)
		assert.Equal(t, &biz.Subscription{
			ID: first.ID, AppID: 5, Status: biz.SubscriptionEnabled, CreatedAt: start, UpdatedAt: start,
		}, first)
		expiring := subscription(2)
		expiring.ExpiresAt = new(start.AddDate(1, 0, 0))
		second, err := repo.Save(ctx, expiring)
		require.NoError(t, err)
		require.NotNil(t, second.ExpiresAt)
		assert.Equal(t, start.AddDate(1, 0, 0), *second.ExpiresAt)

		// 触发唯一键冲突后，仍然可以在同一个事务里查询。
		require.NoError(t, idb.Public.Transaction(ctx, func(txCtx context.Context) error {
			_, err := repo.Save(txCtx, subscription(5))
			require.ErrorIs(t, err, biz.ErrInstalled)
			_, err = repo.List(txCtx)
			return err
		}))

		items, err = repo.List(ctx)
		require.NoError(t, err)
		assert.Equal(t, []*biz.Subscription{first, second}, items, "in the order they were installed")

		later := start.Add(time.Hour)
		change := &biz.Subscription{ID: second.ID, Status: biz.SubscriptionDisabled, UpdatedAt: later}
		want := &biz.Subscription{ID: second.ID, AppID: 2, Status: biz.SubscriptionDisabled, CreatedAt: start, UpdatedAt: later}
		for _, name := range []string{"update", "the same update again"} {
			updated, err := repo.Update(ctx, change)
			require.NoError(t, err, name)
			assert.Equal(t, want, updated, "%s: a nil expiry is written too", name)
		}
		items, err = repo.List(ctx)
		require.NoError(t, err)
		assert.Equal(t, []*biz.Subscription{first, want}, items)

		_, err = repo.Update(ctx, &biz.Subscription{ID: 999, Status: biz.SubscriptionEnabled, UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrNotInstalled)
	})
}

// TestTenantIsolation 检查 1 号租户的开通记录，2 号和 3 号都看不到、改不了，也不妨碍他们开通同一个应用。
func TestTenantIsolation(t *testing.T) {
	repo := NewSubscriptionRepo()
	idbtest.Public(t, open(t), func(base context.Context) {
		owner := mtenant.WithID(base, "1")
		mine, err := repo.Save(owner, subscription(5))
		require.NoError(t, err)

		for _, id := range []uint64{2, 3} {
			ctx := mtenant.WithID(base, strconv.FormatUint(id, 10))
			items, err := repo.List(ctx)
			require.NoError(t, err)
			assert.Empty(t, items, "tenant %d", id)
			_, err = repo.Update(ctx, &biz.Subscription{ID: mine.ID, Status: biz.SubscriptionDisabled, UpdatedAt: start.Add(time.Hour)})
			require.ErrorIs(t, err, biz.ErrNotInstalled, "tenant %d", id)
			theirs, err := repo.Save(ctx, subscription(5))
			require.NoError(t, err, "tenant %d", id)
			assert.NotEqual(t, mine.ID, theirs.ID)
		}

		items, err := repo.List(owner)
		require.NoError(t, err)
		assert.Equal(t, []*biz.Subscription{mine}, items, "nothing changed")
	})
}

// TestUnknownTenant 检查 ctx 里没有租户时一律返回错误，不会读写到别家的数据。
func TestUnknownTenant(t *testing.T) {
	repo := NewSubscriptionRepo()
	idbtest.Public(t, open(t), func(base context.Context) {
		mine, err := repo.Save(mtenant.WithID(base, "1"), subscription(5))
		require.NoError(t, err)

		ctx := base
		_, err = repo.List(ctx)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = repo.Save(ctx, subscription(6))
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = repo.Update(ctx, &biz.Subscription{ID: mine.ID, Status: biz.SubscriptionDisabled, UpdatedAt: start})
		require.ErrorIs(t, err, idb.ErrUnknownTenant)

		items, err := repo.List(mtenant.WithID(base, "1"))
		require.NoError(t, err)
		assert.Equal(t, []*biz.Subscription{mine}, items)
	})
}
