package data

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 SQLite 驱动
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/profiles/queue/migrations"
)

// TestBookRepo 检查真实 SQLite 迁移、重复投递、分页和更新后的唯一约束。
func TestBookRepo(t *testing.T) {
	ctx := t.Context()
	dbs, err := mdb.New(mdb.Config{"default": {"default": {Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "test.db")}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	require.NoError(t, mmigrate.New(dbs, migrations.FS).Up(ctx, mmigrate.Filter{Group: "default"}))
	repo := NewBookRepo(dbs.MustDefault())
	first := biz.ImportItem{ISBN: "9780132350884", Title: "Clean Code"}
	second := biz.ImportItem{ISBN: "9780131103627", Title: "The C Programming Language"}
	require.NoError(t, repo.InsertIfAbsent(ctx, first))
	require.NoError(t, repo.InsertIfAbsent(ctx, second))
	items, total, err := repo.List(ctx, 2, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, items, 1)
	b := items[0]
	assert.Equal(t, first.ISBN, b.ISBN)
	assert.False(t, b.CreatedAt.IsZero())
	b.Title = "Edited"
	require.NoError(t, repo.Update(ctx, &b))
	require.NoError(t, repo.InsertIfAbsent(ctx, first))
	got, err := repo.Get(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, b, got)
	require.NoError(t, repo.Delete(ctx, b.ID))
	_, err = repo.Get(ctx, b.ID)
	assert.ErrorIs(t, err, biz.ErrNotFound)
	assert.ErrorIs(t, repo.Update(ctx, &b), biz.ErrNotFound)
	assert.ErrorIs(t, repo.Delete(ctx, b.ID), biz.ErrNotFound)
}
