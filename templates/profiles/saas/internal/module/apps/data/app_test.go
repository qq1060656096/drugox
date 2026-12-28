package data

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
)

// start 是测试里新建应用、开通应用的时间，精确到微秒。
var start = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)

// open 建一个公共库和两个业务库，放三个租户。
func open(t *testing.T) *mdb.Manager {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return dbs
}

// saveApp 用工厂 biz.NewApp 造一个应用存进去，返回保存后的应用。
func saveApp(t *testing.T, ctx context.Context, repo biz.AppRepo, p biz.CreateAppParams) *biz.App {
	t.Helper()
	a, err := biz.NewApp(t.Context(), p, start)
	require.NoError(t, err)
	saved, err := repo.Save(ctx, a)
	require.NoError(t, err)
	return saved
}

// TestAppRepo 在临时库上执行项目的实际迁移，验证应用的读写和排序。
func TestAppRepo(t *testing.T) {
	repo := NewAppRepo()
	idbtest.Public(t, open(t), func(ctx context.Context) {

		shop := saveApp(t, ctx, repo, biz.CreateAppParams{
			Code: "shop", Name: "商城", Icon: "https://example.com/shop.png", Summary: "卖东西", Detail: "详细介绍\n第二行", Sort: 2,
		})
		require.NotZero(t, shop.ID)
		coupon := saveApp(t, ctx, repo, biz.CreateAppParams{Code: "coupon", Name: "Coupon", ChargeType: biz.ChargePaid, Sort: 1})

		got, err := repo.FindByCode(ctx, "shop")
		require.NoError(t, err)
		assert.Equal(t, shop, got, "the row reads back as saved, times are UTC with microseconds")
		got, err = repo.FindByCode(ctx, "coupon")
		require.NoError(t, err)
		assert.Equal(t, coupon, got, "empty texts read back as empty strings")
		for _, code := range []string{"SHOP", "none"} {
			_, err = repo.FindByCode(ctx, code)
			require.ErrorIs(t, err, biz.ErrNotFound, code)
		}

		a, err := biz.NewApp(ctx, biz.CreateAppParams{Code: "shop", Name: "Another"}, start)
		require.NoError(t, err)
		// 触发唯一键冲突后，仍然可以在同一个事务里查询。
		require.NoError(t, idb.Public.Transaction(ctx, func(txCtx context.Context) error {
			_, err := repo.Save(txCtx, a)
			require.ErrorIs(t, err, biz.ErrCodeTaken)
			_, err = repo.List(txCtx)
			return err
		}))

		items, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Equal(t, []*biz.App{coupon, shop}, items, "by sort")

		// 清空各项、改成 0 也要写进去；编码和创建时间不改
		later := start.Add(time.Hour)
		change := &biz.App{ID: shop.ID, Code: "other", Name: "Store", ChargeType: biz.ChargePaid, Status: biz.StatusOnSale, UpdatedAt: later}
		want := &biz.App{
			ID: shop.ID, Code: "shop", Name: "Store", ChargeType: biz.ChargePaid, Status: biz.StatusOnSale,
			CreatedAt: start, UpdatedAt: later,
		}
		for _, name := range []string{"update", "the same update again"} {
			updated, err := repo.Update(ctx, change)
			require.NoError(t, err, name)
			assert.Equal(t, want, updated, name)
		}
		items, err = repo.List(ctx)
		require.NoError(t, err)
		assert.Equal(t, []*biz.App{want, coupon}, items, "sort 0 comes first, the other app is not changed")

		_, err = repo.Update(ctx, &biz.App{ID: 999, Name: "x", UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrNotFound)
	})
}

// TestDependencies 验证依赖的记和删，记两次、删没有的都不算错。
func TestDependencies(t *testing.T) {
	repo := NewAppRepo()
	idbtest.Public(t, open(t), func(ctx context.Context) {

		deps, err := repo.Dependencies(ctx)
		require.NoError(t, err)
		assert.Empty(t, deps)

		for range 2 {
			require.NoError(t, repo.AddDependency(ctx, 3, 2, start))
		}
		require.NoError(t, repo.AddDependency(ctx, 3, 1, start))
		require.NoError(t, repo.AddDependency(ctx, 2, 1, start))
		deps, err = repo.Dependencies(ctx)
		require.NoError(t, err)
		assert.Equal(t, map[uint64][]uint64{2: {1}, 3: {1, 2}}, deps)

		for range 2 {
			require.NoError(t, repo.RemoveDependency(ctx, 3, 2))
		}
		deps, err = repo.Dependencies(ctx)
		require.NoError(t, err)
		assert.Equal(t, map[uint64][]uint64{2: {1}, 3: {1}}, deps)
	})
}
