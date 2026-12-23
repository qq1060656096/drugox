//drugox:file crud

package biztest

import (
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
)

// TestRepoLifecycle 验证内存仓储的分页、读写和未找到语义。
func TestRepoLifecycle(t *testing.T) {
	ctx := t.Context()
	r := NewRepo(biz.Product{Name: "first"}, biz.Product{Name: "second"})
	page, total, err := r.List(ctx, 1, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, page, 1)
	require.Equal(t, "second", page[0].Name)
	p, err := r.FindByID(ctx, page[0].ID)
	require.NoError(t, err)
	require.Equal(t, page[0], p)
	p.Name = "changed"
	updated, err := r.Update(ctx, p)
	require.NoError(t, err)
	require.Equal(t, p.CreatedAt, updated.CreatedAt)
	got, err := r.FindByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "changed", got.Name)
	require.NoError(t, r.Delete(ctx, p.ID))
	_, err = r.FindByID(ctx, p.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = r.Update(ctx, p)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, r.Delete(ctx, p.ID), biz.ErrNotFound)
}

// TestRepoFailures 检查内存仓储能按操作模拟存储故障。
func TestRepoFailures(t *testing.T) {
	ctx := t.Context()
	r := NewRepo()
	r.FailOn = "save"
	p, err := biz.NewProduct(ctx, biz.CreateProductParams{Name: "x"})
	require.NoError(t, err)
	_, err = r.Save(ctx, p)
	require.ErrorIs(t, err, ErrStorage)
	r.FailOn = "update"
	_, err = r.Update(ctx, &biz.Product{})
	require.ErrorIs(t, err, ErrStorage)
	r.FailOn = "find"
	_, err = r.FindByID(ctx, 1)
	require.ErrorIs(t, err, ErrStorage)
	r.FailOn = "list"
	_, _, err = r.List(ctx, 1, 10)
	require.ErrorIs(t, err, ErrStorage)
	r.FailOn = "delete"
	require.ErrorIs(t, r.Delete(ctx, 1), ErrStorage)
	//drugox:if job
	r.FailOn = "purge"
	_, err = r.PurgeInactive(ctx, time.Now(), 10)
	require.ErrorIs(t, err, ErrStorage)
	//drugox:end
}

//drugox:if job

// TestRepoPurgeInactive 检查内存仓储只删除停用且最后修改时间早于 before 的记录。
func TestRepoPurgeInactive(t *testing.T) {
	ctx := t.Context()
	r := NewRepo(
		biz.Product{Name: "old inactive", Status: biz.StatusInactive},
		biz.Product{Name: "new inactive", Status: biz.StatusInactive},
		biz.Product{Name: "old active", Status: biz.StatusActive},
	)
	old := time.Now().Add(-time.Hour)
	r.SetUpdatedAt(1, old)
	r.SetUpdatedAt(3, old)
	n, err := r.PurgeInactive(ctx, time.Now().Add(-time.Minute), 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	_, err = r.FindByID(ctx, 1)
	require.ErrorIs(t, err, biz.ErrNotFound)
	for _, id := range []uint64{2, 3} {
		_, err := r.FindByID(ctx, id)
		require.NoError(t, err, id)
	}
}

//drugox:end
