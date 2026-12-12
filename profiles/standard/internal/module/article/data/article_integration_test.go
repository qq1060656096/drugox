//go:build integration

package data

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // 注册 memory 缓存驱动
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // 注册 mysql 数据库驱动
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/profiles/standard/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/standard/migrations"
)

// createDatabase 在 DRUGOX_TEST_MYSQL_DSN（不带库名）指向的 MySQL 上建一个随机名字的空库，
// 测试结束时删除，返回连到这个库的 DSN。没有设置环境变量时跳过测试。
func createDatabase(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("DRUGOX_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("DRUGOX_TEST_MYSQL_DSN is not set")
	}
	cfg, err := mysql.ParseDSN(dsn)
	require.NoError(t, err)
	cfg.DBName = "drugox_standard_test_" + strings.ToLower(rand.Text()[:8])

	db, err := sql.Open("mysql", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), "CREATE DATABASE `"+cfg.DBName+"`")
	require.NoError(t, err)
	t.Cleanup(func() { // 先于上面的 Close 执行
		_, err := db.Exec("DROP DATABASE `" + cfg.DBName + "`")
		assert.NoError(t, err)
	})
	return cfg.FormatDSN()
}

// openRepo 建一个临时库，和应用的 migrate up 一样用 mmigrate 执行项目的迁移建表，
// 返回连到这个库、用 memory 缓存的 gormRepo。
// 迁移执行两遍：compose 每次启动都会执行 migrate up，第二遍应当什么都不做。
func openRepo(t *testing.T) *gormRepo {
	t.Helper()
	dsn := createDatabase(t)
	discard := slog.New(slog.DiscardHandler)
	dbs, err := mdb.New(mdb.Config{"default": {"default": {Driver: "mysql", DSN: dsn}}}, mdb.WithLogger(discard))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, dbs.Close()) })

	migrator := mmigrate.New(dbs, migrations.FS, mmigrate.WithLogger(discard))
	for range 2 {
		require.NoError(t, migrator.Up(t.Context(), mmigrate.Filter{}))
	}

	caches, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{"default": {Driver: "memory"}}}, mcache.Env{})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, caches.Close()) })

	repo, ok := NewArticleRepo(dbs.MustDefault(), caches.MustBin("default")).(*gormRepo)
	require.True(t, ok)
	return repo
}

// assertArticle 比较两篇文章。时间按时刻比较：读出来的时间的时区取决于 DSN 的 loc 和缓存，可能和写入时不同。
func assertArticle(t *testing.T, want, got biz.Article) {
	t.Helper()
	assert.True(t, want.CreatedAt.Equal(got.CreatedAt), "created_at: want %v, got %v", want.CreatedAt, got.CreatedAt)
	assert.True(t, want.UpdatedAt.Equal(got.UpdatedAt), "updated_at: want %v, got %v", want.UpdatedAt, got.UpdatedAt)
	want.CreatedAt, want.UpdatedAt = got.CreatedAt, got.UpdatedAt
	assert.Equal(t, want, got)
}

func TestArticleRepo(t *testing.T) {
	repo := openRepo(t)
	ctx := t.Context()

	// 新建三篇文章，ID 依次递增。正文是 20000 个 4 字节字符（80000 字节），超过 TEXT 的上限
	created := make([]biz.Article, 3)
	for i, title := range []string{"First", "Second", "Third"} {
		a := biz.Article{Title: title, Body: strings.Repeat("𠮷", 20000), Status: biz.StatusDraft}
		require.NoError(t, repo.Create(ctx, &a))
		require.NotZero(t, a.ID)
		require.False(t, a.CreatedAt.IsZero())
		assert.Equal(t, a.CreatedAt, a.UpdatedAt)
		created[i] = a
	}

	t.Run("get", func(t *testing.T) {
		for _, want := range created {
			got, err := repo.Get(ctx, want.ID)
			require.NoError(t, err)
			assertArticle(t, want, got)
		}
		_, err := repo.Get(ctx, created[2].ID+100)
		assert.ErrorIs(t, err, biz.ErrNotFound)
	})

	t.Run("list", func(t *testing.T) {
		tests := []struct {
			page, size int
			want       []biz.Article
		}{
			{page: 1, size: 2, want: []biz.Article{created[2], created[1]}},
			{page: 2, size: 2, want: []biz.Article{created[0]}},
			{page: 3, size: 2, want: nil},
			{page: 1, size: 20, want: []biz.Article{created[2], created[1], created[0]}},
		}
		for _, tt := range tests {
			got, total, err := repo.List(ctx, tt.page, tt.size)
			require.NoError(t, err)
			assert.Equal(t, int64(3), total)
			require.Len(t, got, len(tt.want), "page %d size %d", tt.page, tt.size)
			for i := range got {
				assertArticle(t, tt.want[i], got[i])
			}
		}
	})

	t.Run("update", func(t *testing.T) {
		want := created[0]
		a := biz.Article{ID: want.ID, Title: "First v2", Body: "body v2", Status: biz.StatusPublished}
		require.NoError(t, repo.Update(ctx, &a))
		assert.True(t, a.CreatedAt.Equal(want.CreatedAt), "update fills in created_at")
		assert.False(t, a.UpdatedAt.Before(a.CreatedAt))
		got, err := repo.Get(ctx, a.ID)
		require.NoError(t, err)
		assertArticle(t, a, got)

		// 内容不变、同一毫秒内连续更新时 MySQL 报告 0 行，也不能当成不存在
		for range 3 {
			require.NoError(t, repo.Update(ctx, &a))
		}

		missing := biz.Article{ID: created[2].ID + 100, Title: "x", Status: biz.StatusDraft}
		assert.ErrorIs(t, repo.Update(ctx, &missing), biz.ErrNotFound)
	})

	t.Run("delete", func(t *testing.T) {
		id := created[1].ID
		require.NoError(t, repo.Delete(ctx, id))
		_, err := repo.Get(ctx, id)
		require.ErrorIs(t, err, biz.ErrNotFound)
		assert.ErrorIs(t, repo.Delete(ctx, id), biz.ErrNotFound)

		_, total, err := repo.List(ctx, 1, 20)
		require.NoError(t, err)
		assert.Equal(t, int64(2), total)
	})
}

// TestArticleRepoCache 检查 Get 走缓存，修改和删除之后缓存失效。
func TestArticleRepoCache(t *testing.T) {
	repo := openRepo(t)
	ctx := t.Context()
	a := biz.Article{Title: "First", Status: biz.StatusDraft}
	require.NoError(t, repo.Create(ctx, &a))

	_, err := repo.Get(ctx, a.ID)
	require.NoError(t, err)
	// 绕过 repo 直接改库：再读到的还是缓存里的旧内容
	require.NoError(t, repo.db.WithContext(ctx).Model(&record{}).Where("id = ?", a.ID).Update("title", "changed").Error)
	got, err := repo.Get(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, "First", got.Title, "second get is served from cache")

	a.Title = "First v2"
	require.NoError(t, repo.Update(ctx, &a))
	got, err = repo.Get(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, "First v2", got.Title, "update invalidates the cache")

	require.NoError(t, repo.Delete(ctx, a.ID))
	_, err = repo.Get(ctx, a.ID)
	assert.ErrorIs(t, err, biz.ErrNotFound, "delete invalidates the cache")
}

// errCacheDelete 是 failingCache 删除缓存时返回的错误。
var errCacheDelete = errors.New("cache unavailable")

// failingCache 包装一个缓存 bin，Delete 总是返回 errCacheDelete，其他操作照常执行。
type failingCache struct {
	mcache.Cache
}

func (failingCache) Delete(context.Context, ...string) error { return errCacheDelete }

// TestArticleRepoCacheDeleteError 检查修改、删除已经写进库之后删除缓存失败时返回错误：
// 数据已经改了，但缓存里可能还是旧值，要让调用方知道出了错（service 响应 500）。
func TestArticleRepoCacheDeleteError(t *testing.T) {
	repo := openRepo(t)
	repo.cache = failingCache{repo.cache}
	ctx := t.Context()
	a := biz.Article{Title: "First", Status: biz.StatusDraft}
	require.NoError(t, repo.Create(ctx, &a))

	a.Title = "First v2"
	require.ErrorIs(t, repo.Update(ctx, &a), errCacheDelete)
	rec, err := repo.find(ctx, a.ID)
	require.NoError(t, err)
	assert.Equal(t, "First v2", rec.Title, "the change is saved")

	require.ErrorIs(t, repo.Delete(ctx, a.ID), errCacheDelete)
	_, err = repo.find(ctx, a.ID)
	assert.ErrorIs(t, err, biz.ErrNotFound, "the deletion is saved")
}

// TestArticleRepoDatabaseError 检查数据库出错时各方法返回包装后的错误：不当成文章不存在，原错误可以用 errors.As 取出。
func TestArticleRepoDatabaseError(t *testing.T) {
	ctx := t.Context()

	t.Run("table missing", func(t *testing.T) {
		repo := openRepo(t)
		require.NoError(t, repo.db.Migrator().DropTable(&record{}))
		tests := []struct {
			name string
			call func() error
			want string // 错误信息的开头
		}{
			{name: "list", call: func() error { _, _, err := repo.List(ctx, 1, 10); return err }, want: "article: count: "},
			{name: "get", call: func() error { _, err := repo.Get(ctx, 1); return err }, want: "article: get 1: "},
			{name: "create", call: func() error { return repo.Create(ctx, &biz.Article{Title: "t", Status: biz.StatusDraft}) }, want: "article: create: "},
			{name: "update", call: func() error { return repo.Update(ctx, &biz.Article{ID: 1, Title: "t", Status: biz.StatusDraft}) }, want: "article: update 1: "},
			{name: "delete", call: func() error { return repo.Delete(ctx, 1) }, want: "article: delete 1: "},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				err := tt.call()
				require.Error(t, err)
				assert.True(t, strings.HasPrefix(err.Error(), tt.want), "error: %v", err)
				assert.NotErrorIs(t, err, biz.ErrNotFound)
				var mysqlErr *mysql.MySQLError
				require.ErrorAs(t, err, &mysqlErr)
				assert.Equal(t, uint16(1146), mysqlErr.Number, "ER_NO_SUCH_TABLE")
			})
		}
	})

	t.Run("row cannot be read", func(t *testing.T) {
		repo := openRepo(t)
		require.NoError(t, repo.Create(ctx, &biz.Article{Title: "t", Body: "b", Status: biz.StatusDraft}))
		// 把 created_at 改成字符串列并写入不是时间的值：统计总数正常，读出这一行时出错
		table := record{}.TableName()
		require.NoError(t, repo.db.Exec("ALTER TABLE `"+table+"` MODIFY created_at VARCHAR(32) NOT NULL").Error)
		require.NoError(t, repo.db.Exec("UPDATE `"+table+"` SET created_at = 'not a time'").Error)

		items, total, err := repo.List(ctx, 1, 10)
		require.Error(t, err)
		assert.True(t, strings.HasPrefix(err.Error(), "article: list: "), "error: %v", err)
		assert.Nil(t, items)
		assert.Zero(t, total)
	})
}
