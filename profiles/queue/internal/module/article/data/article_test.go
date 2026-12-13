package data

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 SQLite 驱动
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/queue/migrations"
)

// TestArticleRepo 在临时 SQLite 库上执行项目的实际迁移，验证表结构和仓储契约。
func TestArticleRepo(t *testing.T) {
	ctx := t.Context()
	dbs, err := mdb.New(mdb.Config{"default": {"default": {Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "test.db")}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	require.NoError(t, mmigrate.New(dbs, migrations.FS).Up(ctx, mmigrate.Filter{Group: "default"}))
	repo := NewArticleRepo(dbs.MustDefault())

	first := biz.Article{Title: "First", Body: "Original", Status: biz.StatusDraft}
	require.NoError(t, repo.Create(ctx, &first))
	require.NotZero(t, first.ID)
	require.False(t, first.CreatedAt.IsZero())
	require.Equal(t, first.CreatedAt, first.UpdatedAt)
	got, err := repo.Get(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, first, got)

	second := biz.Article{Title: "Second", Body: "Another", Status: biz.StatusPublished}
	require.NoError(t, repo.Create(ctx, &second))
	require.Greater(t, second.ID, first.ID)
	for _, tt := range []struct {
		page int
		want []biz.Article
	}{
		{1, []biz.Article{second}},
		{2, []biz.Article{first}},
		{3, []biz.Article{}},
	} {
		items, total, err := repo.List(ctx, tt.page, 1)
		require.NoError(t, err)
		require.EqualValues(t, 2, total)
		require.Equal(t, tt.want, items, "page %d", tt.page)
	}

	// 和 service 一样只传 ID 和新内容；正文清空也必须写入，仓储要回填两个时间。
	updated := biz.Article{ID: first.ID, Title: "Revised", Status: biz.StatusPublished}
	require.NoError(t, repo.Update(ctx, &updated))
	require.Equal(t, first.ID, updated.ID)
	require.Equal(t, first.CreatedAt, updated.CreatedAt)
	require.False(t, updated.UpdatedAt.Before(first.UpdatedAt))
	got, err = repo.Get(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, "Revised", got.Title)
	require.Equal(t, "", got.Body)
	require.Equal(t, biz.StatusPublished, got.Status)
	require.Equal(t, updated, got)

	require.NoError(t, repo.Delete(ctx, first.ID))
	_, err = repo.Get(ctx, first.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, repo.Update(ctx, &updated), biz.ErrNotFound)
	require.ErrorIs(t, repo.Delete(ctx, first.ID), biz.ErrNotFound)
	items, total, err := repo.List(ctx, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, []biz.Article{second}, items)
}
