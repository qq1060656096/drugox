// Package idbtest 给分租户的模块的测试准备业务库和缓存：按模块的 idb.Tenancy 建临时库、执行项目 migrations 里
// 对应分组的迁移，给出带租户的 ctx 和隔离范围相同的缓存。经过 idb 读写的模块的测试用本包，传入自己 data 包的 Tenancy；
// 不经过 idb 的模块（go tool drugox module new 生成的）用 internal/infra/idbtest。
//
// 临时库用 internal/infra/idbtest 的 Conn 建，每个连接一个：SQLite 项目用临时文件，不需要外部服务；
// 其他数据库的项目要设置测试用的 DSN，没设置时跳过用到数据库的测试，环境变量见那个包的文档。
package idbtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // 注册 memory 缓存驱动
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	plain "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idbtest" // 和本包同名，起个别名
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/migrations"
)

// Tenants 是测试用的租户：TenantDBs 每个租户一个库，Context 用第一个。
var Tenants = []string{"a", "b"}

// Config 返回 tenancy 的模块测试用的数据库配置（database 段的一个分组），库已经建好、还没有表：
// NoTenant、TenantRows 是 default 分组的连接 default；TenantDBs 是 tenant 分组里每个租户（Tenants）一个连接 tenant_<id>。
// SQLite 以外的项目没设置测试用的 DSN（见包文档）时跳过测试。
func Config(tb testing.TB, tenancy idb.Tenancy) mdb.Config {
	tb.Helper()
	if tenancy != idb.TenantDBs {
		return mdb.Config{idb.Group: {"default": plain.Conn(tb, "default")}}
	}
	conns := make(map[string]mdb.ConnConfig)
	for _, id := range Tenants {
		name := "tenant_" + id
		conns[name] = plain.Conn(tb, name)
	}
	return mdb.Config{idb.TenantGroup: conns}
}

// Open 用 Config 建库、执行项目里 tenancy 的分组（tenancy.Group）的迁移，返回库管理器；
// 测试结束时关闭。
func Open(tb testing.TB, tenancy idb.Tenancy) *mdb.Manager {
	tb.Helper()
	dbs, err := mdb.New(tb.Context(), Config(tb, tenancy))
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, dbs.Close()) })
	require.NoError(tb, mmigrate.New(dbs, migrations.FS).Up(tb.Context(), mmigrate.Filter{Group: tenancy.Group()}))
	return dbs
}

// Context 为模块测试绑定业务库，分租户时默认选择 a。
func Context(tb testing.TB, dbs *mdb.Manager, tenancy idb.Tenancy) context.Context {
	tb.Helper()
	ctx := tb.Context()
	if tenancy != idb.NoTenant {
		ctx = mtenant.WithID(ctx, Tenants[0])
	}
	child, err := tenancy.Bind(ctx, dbs)
	require.NoError(tb, err)
	return child
}

// WithTenant 绑定指定租户的身份和业务库。
func WithTenant(tb testing.TB, dbs *mdb.Manager, id string) context.Context {
	tb.Helper()
	ctx, err := idb.TenantDBs.Bind(mtenant.WithID(tb.Context(), id), dbs)
	require.NoError(tb, err)
	return ctx
}

// Cache 返回 tenancy 的模块测试用的进程内缓存，隔离范围和项目里的 bin（tenancy.CacheBin）一致：分租户时按租户隔离。
func Cache(tb testing.TB, tenancy idb.Tenancy) mcache.Cache {
	tb.Helper()
	bin := mcache.BinConfig{Driver: "memory"}
	if tenancy != idb.NoTenant {
		bin.Scope = mcache.ScopeTenant
	}
	name := tenancy.CacheBin()
	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{name: bin}}, mcache.Env{})
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, m.Close()) })
	return m.MustBin(name)
}
