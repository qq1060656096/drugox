package biztest

import (
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestRepoLifecycle(t *testing.T) {
	ctx := t.Context()
	r := NewRepo(biz.Article{Title: "first"}, biz.Article{Title: "second"})
	page, total, err := r.List(ctx, 1, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, page, 1)
	require.Equal(t, "second", page[0].Title)
	a, err := r.Get(ctx, page[0].ID)
	require.NoError(t, err)
	require.Equal(t, page[0], a)
	created := a.CreatedAt
	a.Title = "changed"
	require.NoError(t, r.Update(ctx, &a))
	got, err := r.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "changed", got.Title)
	require.Equal(t, created, got.CreatedAt)
	require.NoError(t, r.Delete(ctx, a.ID))
	_, err = r.Get(ctx, a.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, r.Update(ctx, &a), biz.ErrNotFound)
	require.ErrorIs(t, r.Delete(ctx, a.ID), biz.ErrNotFound)
}
func TestRepoFailures(t *testing.T) {
	ctx := t.Context()
	r := NewRepo()
	r.FailOn = "create"
	require.ErrorIs(t, r.Create(ctx, &biz.Article{}), ErrStorage)
	r.FailOn = "get"
	_, err := r.Get(ctx, 1)
	require.ErrorIs(t, err, ErrStorage)
	r.FailOn = "list"
	_, _, err = r.List(ctx, 1, 10)
	require.ErrorIs(t, err, ErrStorage)
	r.FailOn = "update"
	require.ErrorIs(t, r.Update(ctx, &biz.Article{}), ErrStorage)
	r.FailOn = "delete"
	require.ErrorIs(t, r.Delete(ctx, 1), ErrStorage)
}
func TestRepoRecordsTenantOnFailure(t *testing.T) {
	r := NewRepo()
	r.FailOn = "get"
	r.Err = biz.ErrNotFound
	_, err := r.Get(mtenant.WithID(t.Context(), "shop"), 1)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.Equal(t, "shop", r.Tenant())
}
