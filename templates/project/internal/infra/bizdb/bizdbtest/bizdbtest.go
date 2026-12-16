// Package bizdbtest 给模块的测试准备业务库和缓存：按模块的 bizdb.Tenancy 建临时库、执行项目 migrations 里
// 对应分组的迁移，给出带租户的 ctx 和隔离范围相同的缓存。模块的测试只用本包，传入自己 data 包的 Tenancy。
//
// SQLite 项目用临时文件，不需要外部服务。其他数据库的项目要设置环境变量，没设置时跳过用到数据库的测试；
// 每个测试建自己的库（PostgreSQL、Oracle 是 schema），结束后删掉：
//
//   - MySQL：BIZDB_TEST_MYSQL_DSN，不带库名、能建库删库，如 root:secret@tcp(127.0.0.1:3306)/?parseTime=true
//   - PostgreSQL：BIZDB_TEST_POSTGRES_DSN，连到一个库、能在里面建删 schema，
//     如 postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable
//   - SQL Server：BIZDB_TEST_SQLSERVER_DSN，不带库名、能建库删库，如 sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable
//   - Oracle：BIZDB_TEST_ORACLE_DSN，能建删用户、在别的 schema 里建表读写，如 oracle://system:secret@127.0.0.1:1521/FREEPDB1
package bizdbtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // 注册 memory 缓存驱动
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/migrations"
)

// Tenants 是测试用的租户：TenantDBs 每个租户一个库，Context 用第一个。
var Tenants = []string{"a", "b"}

// Config 返回 tenancy 的模块测试用的数据库配置（database 段的一个分组），库已经建好、还没有表：
// NoTenant、TenantRows 是 business 分组的连接 default；TenantDBs 是 tenant 分组里每个租户（Tenants）一个连接 tenant_<id>。
// SQLite 以外的项目没设置测试用的 DSN（见包文档）时跳过测试。
func Config(tb testing.TB, tenancy bizdb.Tenancy) mdb.Config {
	tb.Helper()
	if tenancy != bizdb.TenantDBs {
		return mdb.Config{bizdb.Group: {"default": connConfig(tb, "default")}}
	}
	conns := make(map[string]mdb.ConnConfig)
	for _, id := range Tenants {
		name := "tenant_" + id
		conns[name] = connConfig(tb, name)
	}
	return mdb.Config{bizdb.TenantGroup: conns}
}

// Open 用 Config 建库、执行项目里 tenancy 的分组（tenancy.Group）的迁移，返回库管理器和模块用的业务库；
// 测试结束时关闭。
func Open(tb testing.TB, tenancy bizdb.Tenancy) (*mdb.Manager, *bizdb.DB) {
	tb.Helper()
	dbs, err := mdb.New(Config(tb, tenancy))
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, dbs.Close()) })
	require.NoError(tb, mmigrate.New(dbs, migrations.FS).Up(tb.Context(), mmigrate.Filter{Group: tenancy.Group()}))
	return dbs, bizdb.New(dbs, tenancy)
}

// Context 返回 tenancy 的模块测试用的 ctx：分租户时带着第一个租户 a，NoTenant 不带租户。
func Context(tb testing.TB, tenancy bizdb.Tenancy) context.Context {
	if tenancy == bizdb.NoTenant {
		return tb.Context()
	}
	return WithTenant(tb.Context(), Tenants[0])
}

// WithTenant 把租户 id 放进 ctx。
func WithTenant(ctx context.Context, id string) context.Context {
	return mtenant.WithID(ctx, id)
}

// Cache 返回 tenancy 的模块测试用的进程内缓存，隔离范围和项目里的 bin（tenancy.CacheBin）一致：分租户时按租户隔离。
func Cache(tb testing.TB, tenancy bizdb.Tenancy) mcache.Cache {
	tb.Helper()
	bin := mcache.BinConfig{Driver: "memory"}
	if tenancy != bizdb.NoTenant {
		bin.Scope = mcache.ScopeTenant
	}
	name := tenancy.CacheBin()
	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{name: bin}}, mcache.Env{})
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, m.Close()) })
	return m.MustBin(name)
}
