//drugox:file crud

package data

import (
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/module/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
)

// newProduct 用工厂 biz.NewProduct 造一条还没保存的记录，和正式代码里交给 Save 的一样。
func newProduct(t *testing.T, p biz.CreateProductParams) *biz.Product {
	t.Helper()
	item, err := biz.NewProduct(t.Context(), p)
	require.NoError(t, err)
	return item
}

// TestRepo 在临时库上执行项目的实际迁移，验证表结构和仓储的增删改查、分页。
func TestRepo(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewProductRepo()
	ctx := mdb.Default.WithDB(t.Context(), db)

	first, err := repo.Save(ctx, newProduct(t, biz.CreateProductParams{Name: "First", Description: "one", Status: biz.StatusActive}))
	require.NoError(t, err)
	require.NotZero(t, first.ID)
	assert.True(t, first.CreatedAt.Equal(first.UpdatedAt))
	second, err := repo.Save(ctx, newProduct(t, biz.CreateProductParams{Name: "Second", Status: biz.StatusInactive}))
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

//drugox:if job

// TestRepoPurgeInactive 检查分批删除停用且最后修改时间早于 before 的记录。
func TestRepoPurgeInactive(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewProductRepo()
	ctx := mdb.Default.WithDB(t.Context(), db)

	old := now().Add(-48 * time.Hour)
	var ids []uint64
	for _, p := range []biz.CreateProductParams{
		{Name: "old inactive 1", Status: biz.StatusInactive},
		{Name: "old inactive 2", Status: biz.StatusInactive},
		{Name: "old inactive 3", Status: biz.StatusInactive},
		{Name: "old active", Status: biz.StatusActive},
		{Name: "new inactive", Status: biz.StatusInactive},
	} {
		saved, err := repo.Save(ctx, newProduct(t, p))
		require.NoError(t, err)
		ids = append(ids, saved.ID)
	}
	require.NoError(t, db.WithContext(ctx).Model(&record{}).Where("id IN ?", ids[:4]).Update("updated_at", old).Error)
	n, err := repo.PurgeInactive(ctx, now().Add(-24*time.Hour), 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "two batches")
	for _, id := range ids[:3] {
		_, err := repo.FindByID(ctx, id)
		require.ErrorIs(t, err, biz.ErrNotFound, "purged")
	}
	for _, id := range ids[3:] {
		_, err := repo.FindByID(ctx, id)
		require.NoError(t, err, "kept")
	}

	n, err = repo.PurgeInactive(ctx, now().Add(time.Second), 2)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	// before 不是 UTC 时按同一时刻比较：一小时前停用的记录不早于东八区的“两小时前”
	_, err = repo.Save(ctx, newProduct(t, biz.CreateProductParams{Name: "recent inactive", Status: biz.StatusInactive}))
	require.NoError(t, err)
	east := time.FixedZone("UTC+8", 8*60*60)
	n, err = repo.PurgeInactive(ctx, now().Add(-2*time.Hour).In(east), 2)
	require.NoError(t, err)
	assert.Zero(t, n, "a non-UTC before is compared as the same instant")
}

//drugox:end
