package idbtest

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // 注册 memory 缓存驱动
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/migrations"
)

const (
	// group 是 Open 建的库所在的分组，即配置里的 database.default，也是项目 migrations/ 下的目录名。
	group = "default"
	// connName 是 Open 建的库在 group 分组里的连接名。
	connName = "default"
	// cacheBin 是 Cache 返回的缓存的 bin，即配置里 cache.bins 的名字。
	cacheBin = "default"
)

// Open 用 Conn 建一个临时库、执行项目 migrations 里 default 分组的迁移（这个分组还没有迁移时只建库），
// 返回库管理器和模块用的连接，即 default 分组的 default 连接；测试结束时关闭。
// SQLite 以外的项目没设置测试用的 DSN（见包文档）时跳过测试。
func Open(tb testing.TB) (*mdb.Manager, *gorm.DB) {
	tb.Helper()
	dbs, err := mdb.New(tb.Context(), mdb.Config{group: {connName: Conn(tb, connName)}})
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, dbs.Close()) })
	require.NoError(tb, mmigrate.New(dbs, migrations.FS).Up(tb.Context(), mmigrate.Filter{Group: group}))
	return dbs, dbs.MustDefault().DB()
}

// Cache 返回模块测试用的进程内缓存，bin 的名字和项目配置里的一样（cache.bins.default）；测试结束时关闭。
func Cache(tb testing.TB) mcache.Cache {
	tb.Helper()
	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{cacheBin: {Driver: "memory"}}}, mcache.Env{})
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, m.Close()) })
	return m.MustBin(cacheBin)
}
