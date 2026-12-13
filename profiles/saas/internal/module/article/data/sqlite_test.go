package data

import (
	"context"
	"errors"
	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
)

// deleteFailure 模拟数据写入成功、缓存失效失败的情况。
type deleteFailure struct {
	mcache.Cache
	err error
}

func (c deleteFailure) Delete(context.Context, ...string) error { return c.err }

// localTenant 在本用例的独立数据库中执行回调。
type localTenant struct{ db *gorm.DB }

func (d localTenant) Use(ctx context.Context, fn func(*gorm.DB) error) error {
	return fn(d.db.WithContext(ctx))
}

func TestRepositoryWithSQLite(t *testing.T) {
	ctx := t.Context()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	mgr, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{"articles": {Driver: "memory"}}}, mcache.Env{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, mgr.Close()) })
	cache := mgr.MustBin("articles")
	repo := NewArticleRepo(localTenant{db}, cache)
	// 无表时区分查询计数、单行读取和各写操作的错误。
	_, _, err = repo.List(ctx, 1, 10)
	require.ErrorContains(t, err, "count")
	_, err = repo.Get(ctx, 1)
	require.ErrorContains(t, err, "get 1")
	a := biz.Article{ID: 1, Title: "first"}
	require.ErrorContains(t, repo.Create(ctx, &a), "create")
	require.ErrorContains(t, repo.Update(ctx, &a), "update 1")
	require.ErrorContains(t, repo.Delete(ctx, 1), "delete 1")
	require.NoError(t, db.AutoMigrate(&record{}))
	a.ID = 0
	require.NoError(t, repo.Create(ctx, &a))
	require.NotZero(t, a.ID)
	require.False(t, a.CreatedAt.IsZero())
	b := biz.Article{Title: "second"}
	require.NoError(t, repo.Create(ctx, &b))
	page, total, err := repo.List(ctx, 1, 1)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, page, 1)
	require.Equal(t, b.ID, page[0].ID)
	got, err := repo.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "first", got.Title)
	a.Title = "updated"
	require.NoError(t, repo.Update(ctx, &a))
	got, err = repo.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "updated", got.Title)
	require.NoError(t, repo.Delete(ctx, a.ID))
	_, err = repo.Get(ctx, a.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, repo.Update(ctx, &a), biz.ErrNotFound)
	require.ErrorIs(t, repo.Delete(ctx, a.ID), biz.ErrNotFound)
	want := errors.New("cache offline")
	broken := NewArticleRepo(localTenant{db}, deleteFailure{cache, want})
	require.ErrorIs(t, broken.Delete(ctx, b.ID), want)
	// 计数仍可执行，只有随后读取文章列表的查询失败。
	errQuery := errors.New("list unavailable")
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:reject_list", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*[]record); ok {
			require.ErrorIs(t, tx.AddError(errQuery), errQuery)
		}
	}))
	_, _, err = repo.List(ctx, 1, 10)
	require.ErrorIs(t, err, errQuery)
	require.ErrorContains(t, err, "list")
}
