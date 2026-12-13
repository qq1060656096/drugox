//go:build integration

package pgstore

import (
	"testing"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/postgres"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/qq1060656096/drugox/profiles/rag/internal/ragtest"
	"github.com/qq1060656096/drugox/profiles/rag/migrations"
	"github.com/stretchr/testify/require"
)

// TestStore 验证事务回滚、来源隔离与同来源并发替换。
func TestStore(t *testing.T) {
	ctx := t.Context()
	mgr, err := mdb.New(mdb.Config{"default": {"default": {Driver: "postgres", DSN: ragtest.Database(t)}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, mgr.Close()) })
	require.NoError(t, mmigrate.New(mgr, migrations.FS).Up(ctx, mmigrate.Filter{}))
	db, err := mgr.MustDefault().DB()
	require.NoError(t, err)
	s := New(db)
	chunk := func(body string, axis int) biz.Embedded {
		v := make([]float32, biz.Dimensions)
		v[axis] = 1
		return biz.Embedded{Chunk: biz.Chunk{Text: body, Paragraph: 1}, Vector: v}
	}
	a, b := chunk("alpha", 0), chunk("beta", 1)
	require.NoError(t, s.Replace(ctx, "doc", "one", []biz.Embedded{b, a}))
	require.NoError(t, s.Replace(ctx, "other", "two", []biz.Embedded{a}))
	hits, err := s.Search(ctx, "one", a.Vector, 2, 0)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	require.Equal(t, "alpha", hits[0].Text)
	require.Equal(t, 0.0, hits[1].Score)
	hits, err = s.Search(ctx, "one", a.Vector, 1, 1)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, 1.0, hits[0].Score)
	// 让第二个片段违反约束，确保整批写入和旧片段的删除一起回滚。
	invalid := chunk("invalid", 0)
	invalid.Paragraph = 0
	require.Error(t, s.Replace(ctx, "doc", "one", []biz.Embedded{chunk("partial", 0), invalid}))
	hits, err = s.Search(ctx, "one", a.Vector, 2, 1)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "alpha", hits[0].Text)
	// 两个写者同时替换同一来源，最后读到的是某一版本，而不是两版的混合。
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, version := range []string{"v1", "v2"} {
		go func() {
			<-start
			c := chunk(version, 0)
			results <- s.Replace(ctx, "doc", "three", []biz.Embedded{c, c})
		}()
	}
	close(start)
	for range 2 {
		require.NoError(t, <-results)
	}
	hits, err = s.Search(ctx, "three", a.Vector, 4, 1)
	require.NoError(t, err)
	require.Len(t, hits, 2)
	require.Equal(t, hits[0].Text, hits[1].Text)
	hits, err = s.Search(ctx, "one", a.Vector, 4, -1)
	require.NoError(t, err)
	require.Empty(t, hits)
	hits, err = s.Search(ctx, "two", a.Vector, 4, 1)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "other", hits[0].Source)
}
