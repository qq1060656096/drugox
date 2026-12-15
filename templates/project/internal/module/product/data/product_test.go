package data

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb/bizdbtest"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
)

// TestRepo 在临时业务库上执行项目的实际迁移，验证表结构和仓储的增删改查、分页。
func TestRepo(t *testing.T) {
	_, db := bizdbtest.Open(t)
	repo := NewProductRepo(db, bizdbtest.Cache(t))
	ctx := bizdbtest.Context(t)

	first := biz.Product{Name: "First", Description: "one", Status: biz.StatusActive}
	require.NoError(t, repo.Create(ctx, &first))
	require.NotZero(t, first.ID)
	assert.True(t, first.CreatedAt.Equal(first.UpdatedAt))
	second := biz.Product{Name: "Second", Status: biz.StatusInactive}
	require.NoError(t, repo.Create(ctx, &second))

	items, total, err := repo.List(ctx, 1, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Len(t, items, 1)
	assert.Equal(t, second.ID, items[0].ID, "newest first")
	items, _, err = repo.List(ctx, 3, 1)
	require.NoError(t, err)
	assert.Empty(t, items)

	got, err := repo.Get(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "First", got.Name)
	assert.True(t, first.CreatedAt.Equal(got.CreatedAt), "created_at keeps millisecond precision")

	updated := biz.Product{ID: first.ID, Name: "Renamed", Status: biz.StatusInactive}
	require.NoError(t, repo.Update(ctx, &updated))
	assert.True(t, first.CreatedAt.Equal(updated.CreatedAt))
	assert.Empty(t, updated.Description, "an empty description is written too")

	require.NoError(t, repo.Delete(ctx, first.ID))
	_, err = repo.Get(ctx, first.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, repo.Delete(ctx, first.ID), biz.ErrNotFound)
	require.ErrorIs(t, repo.Update(ctx, &biz.Product{ID: first.ID, Name: "x"}), biz.ErrNotFound)
}

// TestRepoCache 检查详情走缓存，修改和删除之后不再返回旧值。
func TestRepoCache(t *testing.T) {
	_, db := bizdbtest.Open(t)
	cache := bizdbtest.Cache(t)
	repo := NewProductRepo(db, cache)
	ctx := bizdbtest.Context(t)

	p := biz.Product{Name: "Cached", Status: biz.StatusActive}
	require.NoError(t, repo.Create(ctx, &p))
	_, err := repo.Get(ctx, p.ID)
	require.NoError(t, err)
	cached, err := mcache.GetJSON[record](ctx, cache, cacheKey(p.ID))
	require.NoError(t, err, "the first Get fills the cache")
	assert.Equal(t, "Cached", cached.Name)

	require.NoError(t, repo.Update(ctx, &biz.Product{ID: p.ID, Name: "Fresh"}))
	got, err := repo.Get(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "Fresh", got.Name, "update removes the cached value")

	require.NoError(t, repo.Delete(ctx, p.ID))
	_, err = repo.Get(ctx, p.ID)
	require.ErrorIs(t, err, biz.ErrNotFound, "delete removes the cached value")
}

// TestRepoTenants 在多租户项目里检查：两个租户同一个 ID 的记录互不可见，缓存也按租户隔离；
// ctx 里没有租户、或者租户没有库时拒绝操作，不会落到别的库。单库项目跳过。
func TestRepoTenants(t *testing.T) {
	if !bizdb.MultiTenant {
		t.Skip("single-database project")
	}
	_, db := bizdbtest.Open(t)
	repo := NewProductRepo(db, bizdbtest.Cache(t))
	a := bizdbtest.WithTenant(t.Context(), "a")
	b := bizdbtest.WithTenant(t.Context(), "b")

	pa := biz.Product{Name: "A", Status: biz.StatusActive}
	require.NoError(t, repo.Create(a, &pa))
	pb := biz.Product{Name: "B", Status: biz.StatusActive}
	require.NoError(t, repo.Create(b, &pb))
	require.Equal(t, pa.ID, pb.ID, "each tenant has its own table")
	for range 2 { // 第二轮读缓存
		got, err := repo.Get(a, pa.ID)
		require.NoError(t, err)
		assert.Equal(t, "A", got.Name)
		got, err = repo.Get(b, pb.ID)
		require.NoError(t, err)
		assert.Equal(t, "B", got.Name)
	}

	for name, ctx := range map[string]context.Context{
		"no tenant":      t.Context(),
		"unknown tenant": bizdbtest.WithTenant(t.Context(), "zzz"),
		"invalid tenant": bizdbtest.WithTenant(t.Context(), "A-1"),
	} {
		_, _, err := repo.List(ctx, 1, 10)
		assert.ErrorIs(t, err, bizdb.ErrUnknownTenant, name)
		assert.ErrorIs(t, repo.Create(ctx, &biz.Product{Name: "x"}), bizdb.ErrUnknownTenant, name)
	}
}
