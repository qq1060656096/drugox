package idbtest_test

import (
	"context"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest" // 和上面的同名，起个别名
	"github.com/qq1060656096/drugox/templates/profiles/saas/migrations"
)

// insertGoods 在 tx 上给 ctx 的租户插入一个商品 name。
func insertGoods(ctx context.Context, tx *gorm.DB, name string) error {
	id, err := idb.TenantID(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	return tx.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", id, name, now, now).Error
}

// addGoods 在 ctx 对应的业务库里插入一个商品 name。
func addGoods(t *testing.T, dbs *mdb.Manager, ctx context.Context, name string) {
	t.Helper()
	ctx, err := idb.WithBusiness(public(ctx, dbs), dbs, idb.BusinessConfig{})
	require.NoError(t, err)

	db, err := idb.Business.DB(ctx)
	require.NoError(t, err)
	require.NoError(t, insertGoods(ctx, db, name))
}

// goodsNames 返回 ctx 对应的业务库里所有商品的名字，不分租户。
func goodsNames(t *testing.T, dbs *mdb.Manager, ctx context.Context) []string {
	t.Helper()
	ctx, err := idb.WithBusiness(public(ctx, dbs), dbs, idb.BusinessConfig{})
	require.NoError(t, err)

	db, err := idb.Business.DB(ctx)
	require.NoError(t, err)
	var names []string
	require.NoError(t, db.Raw("SELECT name FROM goods ORDER BY name").Scan(&names).Error)
	return names
}

// setDatabase 把租户 id 的 db_name 改成 name，nil 是 NULL。
func setDatabase(t *testing.T, dbs *mdb.Manager, id uint64, name any) {
	t.Helper()
	res := dbs.MustDefault().DB().WithContext(t.Context()).Exec("UPDATE tenant SET db_name = ? WHERE tenant_id = ?", name, id)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected)
}

// routeError 检查选库失败时没有返回子上下文。
func routeError(t *testing.T, dbs *mdb.Manager, ctx context.Context) error {
	t.Helper()
	child, err := idb.WithBusiness(public(ctx, dbs), dbs, idb.BusinessConfig{})
	require.Error(t, err)
	assert.Nil(t, child)

	return err
}

// TestShared 检查绑定公共库时不看 ctx 里的租户。
func TestShared(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	for name, ctx := range map[string]context.Context{
		"no tenant":      t.Context(),
		"tenant 3":       idbtest.Context(t, 3),
		"unknown tenant": idbtest.Context(t, 99),
	} {
		t.Run(name, func(t *testing.T) {
			ctx := public(ctx, dbs)
			db, err := idb.Public.DB(ctx)
			require.NoError(t, err)
			var n int64
			require.NoError(t, db.Raw("SELECT COUNT(*) FROM tenant").Scan(&n).Error)
			assert.EqualValues(t, 3, n)
		})
	}
}

// TestShards 检查租户 1、2 用同一个业务库，3 用另一个；idb 不过滤 tenant_id，同一个库里的行都看得到。
func TestShards(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	addGoods(t, dbs, idbtest.Context(t, 1), "apple")
	addGoods(t, dbs, idbtest.Context(t, 2), "banana")
	addGoods(t, dbs, idbtest.Context(t, 3), "cherry")

	assert.Equal(t, []string{"apple", "banana"}, goodsNames(t, dbs, idbtest.Context(t, 1)))
	assert.Equal(t, []string{"apple", "banana"}, goodsNames(t, dbs, idbtest.Context(t, 2)))
	assert.Equal(t, []string{"cherry"}, goodsNames(t, dbs, idbtest.Context(t, 3)))

	// 直接看两个业务库的连接，确认行在 db_name 记的那个库里
	for name, want := range map[string]int64{"shop_biz_01": 2, "shop_biz_02": 1} {
		var n int64
		require.NoError(t, dbs.MustConn(idb.BusinessGroup, name).DB().Raw("SELECT COUNT(*) FROM goods").Scan(&n).Error)
		assert.Equal(t, want, n, name)
	}
}

// TestUnknownTenant 检查认不出租户的几种情形都返回 ErrUnknownTenant，也不和 ErrDatabaseNotConfigured 混在一起。
func TestUnknownTenant(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	setDatabase(t, dbs, 1, nil)
	setDatabase(t, dbs, 2, "")
	for name, ctx := range map[string]context.Context{
		"no tenant":         t.Context(),
		"not an integer":    mtenant.WithID(t.Context(), "shop"),
		"not in the table":  idbtest.Context(t, 99),
		"database is null":  idbtest.Context(t, 1),
		"database is empty": idbtest.Context(t, 2),
	} {
		t.Run(name, func(t *testing.T) {
			err := routeError(t, dbs, ctx)
			require.ErrorIs(t, err, idb.ErrUnknownTenant)
			assert.NotErrorIs(t, err, idb.ErrDatabaseNotConfigured)
		})
	}
}

// TestDatabaseNotConfigured 检查租户记的库不在配置里时返回 ErrDatabaseNotConfigured，带着库名，不和 ErrUnknownTenant 混在一起。
func TestDatabaseNotConfigured(t *testing.T) {
	check := func(t *testing.T, err error, database string) {
		t.Helper()
		require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
		assert.NotErrorIs(t, err, idb.ErrUnknownTenant)
		assert.Contains(t, err.Error(), database)
	}
	t.Run("missing database", func(t *testing.T) {
		dbs := idbtest.Open(t)
		idbtest.Seed(t, dbs)
		setDatabase(t, dbs, 1, "shop_biz_99")
		check(t, routeError(t, dbs, idbtest.Context(t, 1)), "shop_biz_99")
	})
	t.Run("missing group", func(t *testing.T) {
		dbs, _ := plain.Open(t)
		idbtest.Seed(t, dbs)
		err := routeError(t, dbs, idbtest.Context(t, 1))
		check(t, err, "shop_biz_01")
	})
}

// TestTransaction 检查公共库、业务库上的事务都是出错回滚、成功提交，回调的错误原样返回。
func TestTransaction(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx := idbtest.Context(t, 1)

	t.Run("business", func(t *testing.T) {
		add := func(name string, result error) error {
			child, err := idb.WithBusiness(public(ctx, dbs), dbs, idb.BusinessConfig{})
			require.NoError(t, err)
			return idb.Business.Transaction(child, func(ctx context.Context) error {
				tx, err := idb.Business.DB(ctx)
				if err != nil {
					return err
				}
				if err := insertGoods(ctx, tx, name); err != nil {
					return err
				}
				return result
			})
		}
		require.Equal(t, assert.AnError, add("apple", assert.AnError))
		assert.Empty(t, goodsNames(t, dbs, ctx), "rolled back")
		require.NoError(t, add("banana", nil))
		assert.Equal(t, []string{"banana"}, goodsNames(t, dbs, ctx), "committed")
	})
	t.Run("public", func(t *testing.T) {
		pool, err := dbs.MustDefault().DB().DB()
		require.NoError(t, err)
		rename := func(name string, result error) error {
			return idb.Public.Transaction(public(ctx, dbs), func(ctx context.Context) error {
				tx, err := idb.Public.DB(ctx)
				if err != nil {
					return err
				}
				if err := tx.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", name, 1).Error; err != nil {
					return err
				}
				return result
			})
		}
		name := func() string {
			var s string
			ctx := public(ctx, dbs)
			db, err := idb.Public.DB(ctx)
			require.NoError(t, err)
			require.NoError(t, db.Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&s).Error)
			return s
		}
		require.Equal(t, assert.AnError, rename("changed", assert.AnError))
		require.Zero(t, pool.Stats().InUse, "rollback returns the connection to the pool")
		assert.Equal(t, "Shop 1", name(), "rolled back")
		require.NoError(t, rename("changed", nil))
		require.Zero(t, pool.Stats().InUse, "commit returns the connection to the pool")
		assert.Equal(t, "changed", name(), "committed")
	})
}

// limitConns 让 dbs 的每个库最多只开一个连接，和 SQLite 项目的配置一样。
func limitConns(t *testing.T, dbs *mdb.Manager) {
	t.Helper()
	for group, conns := range map[string][]string{idb.Group: {"default"}, idb.BusinessGroup: {"shop_biz_01", "shop_biz_02"}} {
		for _, name := range conns {
			sqlDB, err := dbs.MustConn(group, name).DB().DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
		}
	}
}

// TestSingleConnectionPerDatabase 检查每个库只有一个连接时，几个租户同时读写不会互相等待：
// 占着业务库的连接时公共库的连接是空的，说明查完租户就还回去了。
func TestSingleConnectionPerDatabase(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	limitConns(t, dbs)

	timeout, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	errs := make([]error, 12)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			ctx := mtenant.WithID(timeout, strconv.Itoa(i%3+1))
			child, err := idb.WithBusiness(public(ctx, dbs), dbs, idb.BusinessConfig{})
			if err != nil {
				errs[i] = err
				return
			}
			errs[i] = idb.Business.Transaction(child, func(ctx context.Context) error {
				tx, err := idb.Business.DB(ctx)
				if err != nil {
					return err
				}
				if err := insertGoods(ctx, tx, "goods "+strconv.Itoa(i)); err != nil {
					return err
				}

				public, err := idb.Public.DB(ctx)
				if err != nil {
					return err
				}
				var n int64
				return public.Raw("SELECT COUNT(*) FROM tenant").Scan(&n).Error
			})
		})
	}
	wg.Wait()
	for i, err := range errs {
		assert.NoError(t, err, "goroutine %d", i)
	}
	assert.Len(t, goodsNames(t, dbs, idbtest.Context(t, 1)), 8)
	assert.Len(t, goodsNames(t, dbs, idbtest.Context(t, 3)), 4)
}

// currentDatabase 返回连接 cfg 连上后所在的库名（PostgreSQL、Oracle 是 schema 名）。
func currentDatabase(t *testing.T, cfg mdb.ConnConfig) string {
	t.Helper()
	query, ok := map[string]string{
		"mysql":     "SELECT DATABASE()",
		"postgres":  "SELECT current_schema()::text",
		"sqlserver": "SELECT DB_NAME()",
		"oracle":    "SELECT SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') FROM DUAL",
	}[cfg.Driver]
	require.True(t, ok, "unexpected driver %s", cfg.Driver)
	dbs, err := mdb.New(t.Context(), mdb.Config{"probe": {"default": cfg}})
	require.NoError(t, err)
	defer func() { require.NoError(t, dbs.Close()) }()
	var name string
	require.NoError(t, dbs.MustConn("probe", "default").DB().WithContext(t.Context()).Raw(query).Scan(&name).Error)
	require.NotEmpty(t, name)
	return name
}

func public(ctx context.Context, dbs *mdb.Manager) context.Context {
	return idb.Public.WithDB(ctx, dbs.MustDefault().DB())
}

// TestDynamicPools 用两个真实库检查默认连接、动态扩库及数据隔离。
func TestDynamicPools(t *testing.T) {
	first := plain.Conn(t, "first")
	if first.Driver == "sqlite" {
		t.Skip("SQLite uses local files")
	}
	one, two := currentDatabase(t, first), currentDatabase(t, plain.Conn(t, "second"))
	cfg := idb.BusinessConfig(first)
	var host, rawPort string
	if first.Driver == "mysql" {
		base, err := mysql.ParseDSN(first.DSN)
		require.NoError(t, err)
		host, rawPort, err = net.SplitHostPort(base.Addr)
		require.NoError(t, err)
	} else {
		u, err := url.Parse(os.Getenv("IDB_TEST_" + strings.ToUpper(first.Driver) + "_DSN"))
		if err != nil || u.Hostname() == "" || u.Port() == "" || u.User == nil {
			t.Skip("requires a test URL with a host, port and credentials")
		}
		host, rawPort = u.Hostname(), u.Port()
		// Oracle 测试库使用 godror 的本地格式，PostgreSQL 测试库的 search_path 多一个 public，都改用和模板相同的 URL。
		if first.Driver != "sqlserver" {
			q := u.Query()
			if first.Driver == "oracle" {
				q.Set("alterSession", "CURRENT_SCHEMA="+one)
				q.Set("standaloneConnection", "1")
			} else {
				q.Set("search_path", one)
			}
			u.RawQuery = q.Encode()
			cfg.DSN = u.String()
		}
	}
	port, err := strconv.Atoi(rawPort)
	require.NoError(t, err)
	dbs, err := mdb.New(t.Context(), mdb.Config{idb.Group: {"default": plain.Conn(t, "default")}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	// 登记表还没创建时就能连接默认业务库，登记同一地址后继续使用这个池。
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	started := dbs.MustConn(idb.BusinessGroup, one)
	migrate := mmigrate.New(dbs, migrations.FS)
	require.NoError(t, migrate.Up(t.Context(), mmigrate.Filter{Group: idb.Group}))
	idbtest.Seed(t, dbs)
	for _, name := range []string{one, two} {
		now := time.Now().UTC()
		require.NoError(t, dbs.MustDefault().DB().Exec("INSERT INTO business_database (name,host,port,created_at,updated_at) VALUES (?,?,?,?,?)", name, host, port, now, now).Error)
	}
	// 指定默认库时不连接其他业务库，首次请求仍能打开另一个库。
	conns, err := idb.MigrationConnections(t.Context(), dbs, map[string]mdb.ConnConfig{"default": mdb.ConnConfig(cfg)}, one)
	require.NoError(t, err)
	assert.Equal(t, []string{one}, slices.Collect(maps.Keys(conns)))
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	require.Same(t, started, dbs.MustConn(idb.BusinessGroup, one))
	names, err := dbs.Conns(idb.BusinessGroup)
	require.NoError(t, err)
	assert.Equal(t, []string{one}, names)
	var tenants [3]context.Context
	for n, name := range []string{one, one, two} {
		setDatabase(t, dbs, uint64(n+1), name)
		tenants[n], err = idb.WithBusiness(public(idbtest.Context(t, uint64(n+1)), dbs), dbs, cfg)
		require.NoError(t, err)
	}
	require.NoError(t, migrate.Up(t.Context(), mmigrate.Filter{Group: idb.BusinessGroup}))
	for i, want := range []string{"first", "first", "second"} {
		db, err := idb.Business.DB(tenants[i])
		require.NoError(t, err)
		if i != 1 {
			require.NoError(t, insertGoods(tenants[i], db, want))
		}
		var got []string
		require.NoError(t, db.Raw("SELECT name FROM goods").Scan(&got).Error)
		assert.Equal(t, []string{want}, got)
	}

	// 已经开过池，仍要检查本次查到的地址。地址被清空时不能误用旧池。
	pub := dbs.MustDefault().DB()
	require.NoError(t, pub.Exec("UPDATE business_database SET host = NULL, port = NULL WHERE name = ?", one).Error)
	assert.False(t, cfg.Configured(dbs, one, "", 0))
	_, err = idb.WithBusiness(public(idbtest.Context(t, 1), dbs), dbs, cfg)
	require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
}
