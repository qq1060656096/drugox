package idbtest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/migrations"
)

// createRows 是测试用的表的建表语句，五种数据库都能执行。
const createRows = "CREATE TABLE idbtest_rows (id INTEGER PRIMARY KEY, v VARCHAR(64))"

// TestOpen 检查 Open 建的库：default 分组的迁移已经执行完（项目还没有这个分组的迁移时没有要执行的），
// 返回的连接能读写，每次调用是一个新的库。
func TestOpen(t *testing.T) {
	dbs, db := idbtest.Open(t)

	conn, err := dbs.Default()
	require.NoError(t, err, "the manager has the connection default of the group default")
	require.NotNil(t, conn)
	assert.Same(t, conn.DB(), db)

	sts, err := mmigrate.New(dbs, migrations.FS).Status(t.Context(), mmigrate.Filter{Group: "default"})
	require.NoError(t, err)
	for _, st := range sts {
		assert.Equal(t, st.Latest, st.Version, "migrations of the group default are applied")
		assert.Empty(t, st.Pending)
	}

	require.NoError(t, db.Exec(createRows).Error)
	require.NoError(t, db.Exec("INSERT INTO idbtest_rows (id, v) VALUES (?, ?)", 1, "a").Error)
	var v string
	require.NoError(t, db.Raw("SELECT v FROM idbtest_rows WHERE id = ?", 1).Scan(&v).Error)
	assert.Equal(t, "a", v)

	_, other := idbtest.Open(t)
	require.NoError(t, other.Exec(createRows).Error, "another Open gets a database of its own")
	var n int64
	require.NoError(t, other.Raw("SELECT COUNT(*) FROM idbtest_rows").Scan(&n).Error)
	assert.Zero(t, n)
}

// TestCache 检查 Cache 返回的缓存能读写。
func TestCache(t *testing.T) {
	c := idbtest.Cache(t)
	_, err := c.Get(t.Context(), "k")
	assert.ErrorIs(t, err, mcache.ErrMiss)

	require.NoError(t, c.Set(t.Context(), "k", []byte("v"), 0))
	got, err := c.Get(t.Context(), "k")
	require.NoError(t, err)
	assert.Equal(t, []byte("v"), got)
}
