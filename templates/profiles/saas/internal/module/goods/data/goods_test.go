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
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz"
)

// start 是测试里新建商品的时间，精确到微秒。
var start = time.Date(2026, 12, 24, 3, 0, 0, 123456000, time.UTC)

// newRepo 建一个公共库和两个业务库，放三个租户（1、2 在 shop_biz_01，3 在 shop_biz_02），返回仓储和库管理器。
func newRepo(t *testing.T) (biz.GoodsRepo, *mdb.Manager) {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return NewGoodsRepo(), dbs
}

// save 用工厂 biz.NewGoods 造一个商品，存进 ctx 的租户，返回保存后的商品。
func save(t *testing.T, repo biz.GoodsRepo, ctx context.Context, p biz.CreateGoodsParams) *biz.Goods {
	t.Helper()
	g, err := biz.NewGoods(ctx, p, start)
	require.NoError(t, err)
	saved, err := repo.Save(ctx, g)
	require.NoError(t, err)
	return saved
}

// TestRepo 在临时库上执行项目的实际迁移，验证表结构和仓储的增删改查、分页。
func TestRepo(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {

		first := save(t, repo, ctx, biz.CreateGoodsParams{Name: "钢笔", Price: new(int64(1250))})
		require.NotZero(t, first.ID)
		assert.Equal(t, &biz.Goods{ID: first.ID, Name: "钢笔", Price: 1250, Status: biz.StatusOnSale, CreatedAt: start, UpdatedAt: start}, first)
		second := save(t, repo, ctx, biz.CreateGoodsParams{Name: "Ink", Price: new(int64(0)), Status: biz.StatusOffSale})

		got, err := repo.FindByID(ctx, first.ID)
		require.NoError(t, err)
		assert.Equal(t, first, got, "the row reads back as saved, times are UTC with microseconds")

		items, total, err := repo.List(ctx, 1, 1)
		require.NoError(t, err)
		assert.EqualValues(t, 2, total)
		assert.Equal(t, []*biz.Goods{second}, items, "newest first")
		items, _, err = repo.List(ctx, 2, 1)
		require.NoError(t, err)
		assert.Equal(t, []*biz.Goods{first}, items)
		items, total, err = repo.List(ctx, 3, 1)
		require.NoError(t, err)
		assert.Empty(t, items)
		assert.EqualValues(t, 2, total)

		later := start.Add(time.Hour)
		want := &biz.Goods{ID: first.ID, Name: "Pencil", Price: 0, Status: biz.StatusOffSale, CreatedAt: start, UpdatedAt: later}
		change := &biz.Goods{ID: first.ID, Name: "Pencil", Price: 0, Status: biz.StatusOffSale, UpdatedAt: later}
		for _, name := range []string{"update", "the same update again"} {
			updated, err := repo.Update(ctx, change)
			require.NoError(t, err, name)
			assert.Equal(t, want, updated, "%s: a price of 0 is written too, created_at is kept", name)
		}
		got, err = repo.FindByID(ctx, second.ID)
		require.NoError(t, err)
		assert.Equal(t, second, got, "other goods are not changed")

		require.NoError(t, repo.Delete(ctx, first.ID))
		_, err = repo.FindByID(ctx, first.ID)
		require.ErrorIs(t, err, biz.ErrNotFound)
		require.ErrorIs(t, repo.Delete(ctx, first.ID), biz.ErrNotFound)
		_, err = repo.Update(ctx, change)
		require.ErrorIs(t, err, biz.ErrNotFound)
		_, total, err = repo.List(ctx, 1, 10)
		require.NoError(t, err)
		assert.EqualValues(t, 1, total)
	})
}

// TestColumnDefaults 检查表 goods 里没写的列是迁移里定的默认值：单价是 0，已经上架。
func TestColumnDefaults(t *testing.T) {
	_, dbs := newRepo(t)
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		db, err := idb.Business.DB(ctx)
		require.NoError(t, err)
		require.NoError(t, db.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, "钢笔", start, start).Error)
		var got record
		require.NoError(t, db.Where("tenant_id = ? AND name = ?", 1, "钢笔").First(&got).Error)
		assert.Zero(t, got.Price)
		assert.EqualValues(t, biz.StatusOnSale, got.Status)
		assert.True(t, start.Equal(got.CreatedAt), "want %s, got %s", start, got.CreatedAt)
	})
}

// TestTenantIsolation 检查 1 号租户的商品，2 号（同一个业务库）和 3 号（别的业务库）都看不到、改不了、删不掉，
// 列表和总数里也没有。
func TestTenantIsolation(t *testing.T) {
	repo, dbs := newRepo(t)
	var mine *biz.Goods
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		// 业务库各自从 1 开始编号，用 1 号的第二件商品测试，避免和 3 号自己的第一件 ID 相同。
		save(t, repo, ctx, biz.CreateGoodsParams{Name: "one-a", Price: new(int64(0))})
		mine = save(t, repo, ctx, biz.CreateGoodsParams{Name: "one-b", Price: new(int64(100))})
	})
	for id, name := range map[uint64]string{2: "two", 3: "three"} {
		idbtest.Business(t, dbs, id, func(ctx context.Context) {
			theirs := save(t, repo, ctx, biz.CreateGoodsParams{Name: name, Price: new(int64(0))})
			_, err := repo.FindByID(ctx, mine.ID)
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d reads", id)
			_, err = repo.Update(ctx, &biz.Goods{ID: mine.ID, Name: "stolen", Status: biz.StatusOffSale, UpdatedAt: start.Add(time.Hour)})
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d updates", id)
			assert.ErrorIs(t, repo.Delete(ctx, mine.ID), biz.ErrNotFound, "tenant %d deletes", id)

			items, total, err := repo.List(ctx, 1, 10)
			require.NoError(t, err)
			assert.EqualValues(t, 1, total, "tenant %d counts only its own goods", id)
			assert.Equal(t, []*biz.Goods{theirs}, items, "tenant %d lists only its own goods", id)
		})
	}

	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		got, err := repo.FindByID(ctx, mine.ID)
		require.NoError(t, err)
		assert.Equal(t, mine, got, "the goods is untouched")
		_, total, err := repo.List(ctx, 1, 10)
		require.NoError(t, err)
		assert.EqualValues(t, 2, total)
	})

	// 直接看两个业务库，确认行存在租户自己的库里，tenant_id 填对了
	for name, want := range map[string][]uint64{"shop_biz_01": {1, 1, 2}, "shop_biz_02": {3}} {
		var ids []uint64
		db := dbs.MustConn(idb.BusinessGroup, name).DB().WithContext(t.Context())
		require.NoError(t, db.Raw("SELECT tenant_id FROM goods ORDER BY tenant_id").Scan(&ids).Error)
		assert.Equal(t, want, ids, name)
	}
}

// TestUnknownTenant 检查无法选库时不会调用仓储。
func TestUnknownTenant(t *testing.T) {
	_, dbs := newRepo(t)
	for name, ctx := range map[string]context.Context{
		"no tenant":        t.Context(),
		"not in the table": idbtest.Context(t, 99),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := idb.WithBusiness(idb.Public.WithDB(ctx, dbs.MustDefault().DB()), dbs, idb.BusinessConfig{})
			require.ErrorIs(t, err, idb.ErrUnknownTenant)
		})
	}
}

// TestMissingDatabase 检查漏传数据库句柄时各方法都返回错误，不会回退到默认库。
func TestMissingDatabase(t *testing.T) {
	repo := NewGoodsRepo()
	ctx := idbtest.Context(t, 1)
	g := &biz.Goods{ID: 1, Name: "Pen", Status: biz.StatusOnSale, CreatedAt: start, UpdatedAt: start}
	_, err := repo.Save(ctx, g)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, err = repo.Update(ctx, g)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, err = repo.FindByID(ctx, g.ID)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, _, err = repo.List(ctx, 1, 10)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	require.ErrorIs(t, repo.Delete(ctx, g.ID), mdb.ErrDatabaseNotFound)
}

// TestUpdateRollback 检查同一个仓储在普通上下文写入，在事务里修改后回滚，再读到原值。
func TestUpdateRollback(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		saved := save(t, repo, ctx, biz.CreateGoodsParams{Name: "Pen", Price: new(int64(0))})
		err := idb.Business.Transaction(ctx, func(ctx context.Context) error {
			change := *saved
			change.Name = "Pencil"
			updated, err := repo.Update(ctx, &change)
			require.NoError(t, err)
			assert.Equal(t, change.Name, updated.Name)
			return assert.AnError
		})
		require.ErrorIs(t, err, assert.AnError)
		got, err := repo.FindByID(ctx, saved.ID)
		require.NoError(t, err)
		assert.Equal(t, saved, got)
	})
}

// TestRowsWithoutTenant 检查 rows 自己也不放过没有租户的查询：带着错误，读、数、改、删都不执行。
func TestRowsWithoutTenant(t *testing.T) {
	repo, dbs := newRepo(t)
	var kept *biz.Goods
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		kept = save(t, repo, ctx, biz.CreateGoodsParams{Name: "Pen", Price: new(int64(0))})
	})
	tx := dbs.MustConn(idb.BusinessGroup, "shop_biz_01").DB().WithContext(t.Context())

	var recs []record
	require.ErrorIs(t, rows(tx).Find(&recs).Error, idb.ErrUnknownTenant)
	assert.Empty(t, recs)
	var total int64
	require.ErrorIs(t, rows(tx).Count(&total).Error, idb.ErrUnknownTenant)
	assert.Zero(t, total)
	require.ErrorIs(t, rows(tx).Where("goods_id = ?", kept.ID).Updates(map[string]any{"name": "x"}).Error, idb.ErrUnknownTenant)
	require.ErrorIs(t, rows(tx).Where("goods_id = ?", kept.ID).Delete(&record{}).Error, idb.ErrUnknownTenant)

	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		got, err := repo.FindByID(ctx, kept.ID)
		require.NoError(t, err)
		assert.Equal(t, kept, got)
	})
}
