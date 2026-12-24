package data

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/biz"
)

// start 是测试里新建商品的时间，精确到微秒。
var start = time.Date(2026, 12, 24, 3, 0, 0, 123456000, time.UTC)

// newRepo 建一个公共库和两个业务库，放三个租户（1、2 在 shop_biz_01，3 在 shop_biz_02），返回连着它们的仓储和库管理器。
func newRepo(t *testing.T) (biz.GoodsRepo, *mdb.Manager) {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return NewGoodsRepo(NewData(idb.New(dbs, Tenancy))), dbs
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
	repo, _ := newRepo(t)
	ctx := idbtest.Context(t, 1)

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
}

// TestTenantIsolation 检查 1 号租户的商品，2 号（同一个业务库）和 3 号（别的业务库）都看不到、改不了、删不掉，
// 列表和总数里也没有。
func TestTenantIsolation(t *testing.T) {
	repo, dbs := newRepo(t)
	ctx1, ctx2, ctx3 := idbtest.Context(t, 1), idbtest.Context(t, 2), idbtest.Context(t, 3)
	// 1 号建两个：业务库各自从 1 开始编号，3 号自己的那个和 1 号的第一个 ID 一样，不能拿来试 3 号，用第二个
	save(t, repo, ctx1, biz.CreateGoodsParams{Name: "one-a", Price: new(int64(0))})
	mine := save(t, repo, ctx1, biz.CreateGoodsParams{Name: "one-b", Price: new(int64(100))})
	theirs := map[uint64]*biz.Goods{
		2: save(t, repo, ctx2, biz.CreateGoodsParams{Name: "two", Price: new(int64(0))}),
		3: save(t, repo, ctx3, biz.CreateGoodsParams{Name: "three", Price: new(int64(0))}),
	}

	for id, ctx := range map[uint64]context.Context{2: ctx2, 3: ctx3} {
		_, err := repo.FindByID(ctx, mine.ID)
		assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d reads", id)
		_, err = repo.Update(ctx, &biz.Goods{ID: mine.ID, Name: "stolen", Status: biz.StatusOffSale, UpdatedAt: start.Add(time.Hour)})
		assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d updates", id)
		assert.ErrorIs(t, repo.Delete(ctx, mine.ID), biz.ErrNotFound, "tenant %d deletes", id)

		items, total, err := repo.List(ctx, 1, 10)
		require.NoError(t, err)
		assert.EqualValues(t, 1, total, "tenant %d counts only its own goods", id)
		assert.Equal(t, []*biz.Goods{theirs[id]}, items, "tenant %d lists only its own goods", id)
	}

	got, err := repo.FindByID(ctx1, mine.ID)
	require.NoError(t, err)
	assert.Equal(t, mine, got, "the goods is untouched")
	_, total, err := repo.List(ctx1, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)

	// 直接看两个业务库，确认行存在租户自己的库里，tenant_id 填对了
	for name, want := range map[string][]uint64{"shop_biz_01": {1, 1, 2}, "shop_biz_02": {3}} {
		var ids []uint64
		db := dbs.MustConn(idb.BusinessGroup, name).WithContext(t.Context())
		require.NoError(t, db.Raw("SELECT tenant_id FROM goods ORDER BY tenant_id").Scan(&ids).Error)
		assert.Equal(t, want, ids, name)
	}
}

// TestUnknownTenant 检查 ctx 里没有租户、租户不存在时，每个方法都返回 idb.ErrUnknownTenant，不会当成“商品不存在”。
func TestUnknownTenant(t *testing.T) {
	repo, _ := newRepo(t)
	for name, ctx := range map[string]context.Context{
		"no tenant":        t.Context(),
		"not in the table": idbtest.Context(t, 99),
	} {
		t.Run(name, func(t *testing.T) {
			g := &biz.Goods{ID: 1, Name: "Pen", Status: biz.StatusOnSale, CreatedAt: start, UpdatedAt: start}
			_, err := repo.Save(ctx, &biz.Goods{Name: "Pen", Status: biz.StatusOnSale, CreatedAt: start, UpdatedAt: start})
			assert.ErrorIs(t, err, idb.ErrUnknownTenant, "save")
			_, err = repo.Update(ctx, g)
			assert.ErrorIs(t, err, idb.ErrUnknownTenant, "update")
			_, err = repo.FindByID(ctx, 1)
			assert.ErrorIs(t, err, idb.ErrUnknownTenant, "find")
			_, _, err = repo.List(ctx, 1, 10)
			assert.ErrorIs(t, err, idb.ErrUnknownTenant, "list")
			assert.ErrorIs(t, repo.Delete(ctx, 1), idb.ErrUnknownTenant, "delete")
		})
	}
}

// TestRowsWithoutTenant 检查 rows 自己也不放过没有租户的查询：带着错误，读、数、改、删都不执行。
func TestRowsWithoutTenant(t *testing.T) {
	repo, dbs := newRepo(t)
	kept := save(t, repo, idbtest.Context(t, 1), biz.CreateGoodsParams{Name: "Pen", Price: new(int64(0))})
	tx := dbs.MustConn(idb.BusinessGroup, "shop_biz_01").WithContext(t.Context())

	var recs []record
	require.ErrorIs(t, rows(tx).Find(&recs).Error, idb.ErrUnknownTenant)
	assert.Empty(t, recs)
	var total int64
	require.ErrorIs(t, rows(tx).Count(&total).Error, idb.ErrUnknownTenant)
	assert.Zero(t, total)
	require.ErrorIs(t, rows(tx).Where("goods_id = ?", kept.ID).Updates(map[string]any{"name": "x"}).Error, idb.ErrUnknownTenant)
	require.ErrorIs(t, rows(tx).Where("goods_id = ?", kept.ID).Delete(&record{}).Error, idb.ErrUnknownTenant)

	got, err := repo.FindByID(idbtest.Context(t, 1), kept.ID)
	require.NoError(t, err)
	assert.Equal(t, kept, got)
}
