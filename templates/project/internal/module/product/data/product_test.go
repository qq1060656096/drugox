//drugox:file crud

package data

import (
	//drugox:if (tenant_rows || tenant_dbs) && job
	"context"
	//drugox:end
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	//drugox:if job
	"gorm.io/gorm"
	//drugox:end

	"github.com/qq1060656096/drugox/mcache"

	//drugox:if tenant_rows || tenant_dbs
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	//drugox:end
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb/bizdbtest"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
)

// TestRepo 在临时业务库上执行项目的实际迁移，验证表结构和仓储的增删改查、分页。
func TestRepo(t *testing.T) {
	_, db := bizdbtest.Open(t, Tenancy)
	repo := NewProductRepo(NewData(db, bizdbtest.Cache(t, Tenancy)))
	ctx := bizdbtest.Context(t, Tenancy)

	first, err := repo.Save(ctx, &biz.Product{Name: "First", Description: "one", Status: biz.StatusActive})
	require.NoError(t, err)
	require.NotZero(t, first.ID)
	assert.True(t, first.CreatedAt.Equal(first.UpdatedAt))
	second, err := repo.Save(ctx, &biz.Product{Name: "Second", Status: biz.StatusInactive})
	require.NoError(t, err)

	items, total, err := repo.List(ctx, 1, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	require.Len(t, items, 1)
	assert.Equal(t, second.ID, items[0].ID, "newest first")
	items, _, err = repo.List(ctx, 3, 1)
	require.NoError(t, err)
	assert.Empty(t, items)

	got, err := repo.FindByID(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "First", got.Name)
	assert.True(t, first.CreatedAt.Equal(got.CreatedAt), "created_at keeps millisecond precision")

	updated, err := repo.Update(ctx, &biz.Product{ID: first.ID, Name: "Renamed", Status: biz.StatusInactive})
	require.NoError(t, err)
	assert.True(t, first.CreatedAt.Equal(updated.CreatedAt))
	assert.Empty(t, updated.Description, "an empty description is written too")

	require.NoError(t, repo.Delete(ctx, first.ID))
	_, err = repo.FindByID(ctx, first.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, repo.Delete(ctx, first.ID), biz.ErrNotFound)
	_, err = repo.Update(ctx, &biz.Product{ID: first.ID, Name: "x"})
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestRepoCache 检查详情走缓存，修改和删除之后不再返回旧值。
func TestRepoCache(t *testing.T) {
	_, db := bizdbtest.Open(t, Tenancy)
	cache := bizdbtest.Cache(t, Tenancy)
	repo := NewProductRepo(NewData(db, cache))
	ctx := bizdbtest.Context(t, Tenancy)

	p, err := repo.Save(ctx, &biz.Product{Name: "Cached", Status: biz.StatusActive})
	require.NoError(t, err)
	_, err = repo.FindByID(ctx, p.ID)
	require.NoError(t, err)
	cached, err := mcache.GetJSON[record](ctx, cache, cacheKey(p.ID))
	require.NoError(t, err, "the first FindByID fills the cache")
	assert.Equal(t, "Cached", cached.Name)

	_, err = repo.Update(ctx, &biz.Product{ID: p.ID, Name: "Fresh"})
	require.NoError(t, err)
	got, err := repo.FindByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, "Fresh", got.Name, "update removes the cached value")

	require.NoError(t, repo.Delete(ctx, p.ID))
	_, err = repo.FindByID(ctx, p.ID)
	require.ErrorIs(t, err, biz.ErrNotFound, "delete removes the cached value")
}

//drugox:if tenant_rows || tenant_dbs

// TestRepoTenants 检查租户之间互不可见（缓存也按租户隔离）：租户 b 用租户 a 的记录 ID 读不到 a 的记录；
// ctx 里没有租户时拒绝操作。
func TestRepoTenants(t *testing.T) {
	_, db := bizdbtest.Open(t, Tenancy)
	repo := NewProductRepo(NewData(db, bizdbtest.Cache(t, Tenancy)))
	a := bizdbtest.WithTenant(t.Context(), "a")
	b := bizdbtest.WithTenant(t.Context(), "b")

	pa, err := repo.Save(a, &biz.Product{Name: "A", Status: biz.StatusActive})
	require.NoError(t, err)
	pb, err := repo.Save(b, &biz.Product{Name: "B", Status: biz.StatusActive})
	require.NoError(t, err)
	for range 2 { // 第二轮读缓存
		got, err := repo.FindByID(a, pa.ID)
		require.NoError(t, err)
		assert.Equal(t, "A", got.Name)
		got, err = repo.FindByID(b, pa.ID)
		if err == nil {
			assert.Equal(t, "B", got.Name, "each tenant has its own table and the same ID")
		} else {
			require.ErrorIs(t, err, biz.ErrNotFound, "the rows of other tenants are invisible")
		}
	}
	_, total, err := repo.List(b, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	if pa.ID != pb.ID {
		require.ErrorIs(t, repo.Delete(b, pa.ID), biz.ErrNotFound, "a tenant cannot delete the rows of another")
		_, err = repo.Update(b, &biz.Product{ID: pa.ID, Name: "x"})
		require.ErrorIs(t, err, biz.ErrNotFound)
	}

	noTenant := t.Context()
	_, _, err = repo.List(noTenant, 1, 10)
	assert.ErrorIs(t, err, bizdb.ErrUnknownTenant)
	_, err = repo.Save(noTenant, &biz.Product{Name: "x"})
	assert.ErrorIs(t, err, bizdb.ErrUnknownTenant)
	_, err = repo.FindByID(noTenant, pa.ID)
	assert.ErrorIs(t, err, bizdb.ErrUnknownTenant, "the cache of the tenant bin fails first")
}

//drugox:end
//drugox:if job

// TestRepoPurgeInactive 检查分批删除停用且最后修改时间早于 before 的记录，并删除它们的缓存。
func TestRepoPurgeInactive(t *testing.T) {
	_, db := bizdbtest.Open(t, Tenancy)
	repo := NewProductRepo(NewData(db, bizdbtest.Cache(t, Tenancy)))
	ctx := bizdbtest.Context(t, Tenancy)

	old := now().Add(-48 * time.Hour)
	var ids []uint64
	for _, p := range []biz.Product{
		{Name: "old inactive 1", Status: biz.StatusInactive},
		{Name: "old inactive 2", Status: biz.StatusInactive},
		{Name: "old inactive 3", Status: biz.StatusInactive},
		{Name: "old active", Status: biz.StatusActive},
		{Name: "new inactive", Status: biz.StatusInactive},
	} {
		saved, err := repo.Save(ctx, &p)
		require.NoError(t, err)
		ids = append(ids, saved.ID)
	}
	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Model(&record{}).Where("id IN ?", ids[:4]).Update("updated_at", old).Error
	}))
	_, err := repo.FindByID(ctx, ids[0]) // 放进缓存
	require.NoError(t, err)

	n, err := repo.PurgeInactive(ctx, now().Add(-24*time.Hour), 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "two batches")
	for _, id := range ids[:3] {
		_, err := repo.FindByID(ctx, id)
		require.ErrorIs(t, err, biz.ErrNotFound, "purged, the cache too")
	}
	for _, id := range ids[3:] {
		_, err := repo.FindByID(ctx, id)
		require.NoError(t, err, "kept")
	}

	n, err = repo.PurgeInactive(ctx, now().Add(time.Second), 2)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	// before 不是 UTC 时按同一时刻比较：一小时前停用的记录不早于东八区的“两小时前”
	_, err = repo.Save(ctx, &biz.Product{Name: "recent inactive", Status: biz.StatusInactive})
	require.NoError(t, err)
	east := time.FixedZone("UTC+8", 8*60*60)
	n, err = repo.PurgeInactive(ctx, now().Add(-2*time.Hour).In(east), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "a non-UTC before is compared as the same instant")
}

//drugox:end
//drugox:if (tenant_rows || tenant_dbs) && job

// TestRepoPurgeInactiveTenants 检查清理处理所有租户的记录，缓存按记录的租户删除。
func TestRepoPurgeInactiveTenants(t *testing.T) {
	_, db := bizdbtest.Open(t, Tenancy)
	repo := NewProductRepo(NewData(db, bizdbtest.Cache(t, Tenancy)))
	tenants := []context.Context{bizdbtest.WithTenant(t.Context(), "a"), bizdbtest.WithTenant(t.Context(), "b")}
	var ids []uint64
	for _, ctx := range tenants {
		p, err := repo.Save(ctx, &biz.Product{Name: "x", Status: biz.StatusInactive})
		require.NoError(t, err)
		_, err = repo.FindByID(ctx, p.ID) // 放进缓存
		require.NoError(t, err)
		ids = append(ids, p.ID)
	}

	n, err := repo.PurgeInactive(t.Context(), now().Add(time.Minute), 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	for i, ctx := range tenants {
		_, err := repo.FindByID(ctx, ids[i])
		require.ErrorIs(t, err, biz.ErrNotFound, "the cache of each tenant is removed")
	}
}

//drugox:end
