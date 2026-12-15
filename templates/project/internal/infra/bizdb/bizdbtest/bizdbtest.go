// Package bizdbtest 给模块的测试准备业务库和缓存：建临时库、执行项目 migrations 里 business 分组的迁移，
// 按项目是单库还是多租户给出 ctx。模块的测试只用本包，两种项目里不用改。
//
// SQLite 项目用临时文件，不需要外部服务。MySQL 项目要设置环境变量 BIZDB_TEST_MYSQL_DSN
// （不带库名、能建库删库的 DSN，如 root:secret@tcp(127.0.0.1:3306)/?parseTime=true），没设置时跳过用到数据库的测试；
// 每个测试建自己的库，结束后删掉。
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

// Tenants 返回测试用的租户：多租户项目是 a、b；单库项目是一个空 ID，表示不带租户。
func Tenants() []string {
	if bizdb.MultiTenant {
		return []string{"a", "b"}
	}
	return []string{""}
}

// Config 返回测试用的业务库配置（database 段里 business 分组的部分），库已经建好、还没有表。
// 多租户项目每个租户（Tenants）一个连接 tenant_<id>；单库项目一个连接 default。
// MySQL 项目没设置 BIZDB_TEST_MYSQL_DSN 时跳过测试。
func Config(t testing.TB) mdb.Config {
	t.Helper()
	conns := make(map[string]mdb.ConnConfig)
	for _, id := range Tenants() {
		name := "default"
		if id != "" {
			name = "tenant_" + id
		}
		conns[name] = connConfig(t, name)
	}
	return mdb.Config{bizdb.Group: conns}
}

// Open 用 Config 建库、执行项目的迁移，返回库管理器和业务库；测试结束时关闭。
func Open(t testing.TB) (*mdb.Manager, *bizdb.DB) {
	t.Helper()
	dbs, err := mdb.New(Config(t))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	require.NoError(t, mmigrate.New(dbs, migrations.FS).Up(t.Context(), mmigrate.Filter{Group: bizdb.Group}))
	return dbs, bizdb.New(dbs)
}

// Context 返回测试用的 ctx：多租户项目带着第一个租户 a，单库项目不带租户。
func Context(t testing.TB) context.Context {
	return WithTenant(t.Context(), Tenants()[0])
}

// WithTenant 把租户 id 放进 ctx；id 为空（单库项目）时原样返回。
func WithTenant(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return mtenant.WithID(ctx, id)
}

// Cache 返回测试用的进程内缓存 bin，隔离范围和项目的 bin default 一致：多租户项目按租户隔离。
func Cache(t testing.TB) mcache.Cache {
	t.Helper()
	bin := mcache.BinConfig{Driver: "memory"}
	if bizdb.MultiTenant {
		bin.Scope = mcache.ScopeTenant
	}
	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{"default": bin}}, mcache.Env{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, m.Close()) })
	return m.MustBin("default")
}
