package idb_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest" // 和上面的同名，起个别名
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/isequence"
	"github.com/qq1060656096/drugox/templates/profiles/saas/migrations"
)

// TestTenancy 检查每种方式的名字和分组。
func TestTenancy(t *testing.T) {
	for _, tc := range []struct {
		tenancy     idb.Tenancy
		name, group string
	}{
		{idb.NoTenant, "NoTenant", "default"},
		{idb.TenantRows, "TenantRows", "default"},
		{idb.TenantShards, "TenantShards", "business"},
	} {
		assert.Equal(t, tc.name, tc.tenancy.String())
		assert.Equal(t, tc.group, tc.tenancy.Group(), tc.name)
		assert.Equal(t, tc.tenancy, idb.New(nil, tc.tenancy).Tenancy(), tc.name)
	}
	assert.Equal(t, "Tenancy(9)", idb.Tenancy(9).String())
}

// insertGoods 在 tx 上给 ctx 的租户插入一个商品 name。
func insertGoods(ctx context.Context, tx *gorm.DB, name string) error {
	id, err := idb.TenantID(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	return tx.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", id, name, now, now).Error
}

// addGoods 在 ctx 对应的业务库里插入一个商品 name，用来分辨 Use 用的是哪个库。
func addGoods(t *testing.T, db *idb.DB, ctx context.Context, name string) {
	t.Helper()
	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error { return insertGoods(ctx, tx, name) }))
}

// goodsNames 返回 ctx 对应的业务库里所有商品的名字，不分租户。
func goodsNames(t *testing.T, db *idb.DB, ctx context.Context) []string {
	t.Helper()
	var names []string
	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Raw("SELECT name FROM goods ORDER BY name").Scan(&names).Error
	}))
	return names
}

// setDatabase 把租户 id 的 db_name 改成 name，nil 是 NULL。
func setDatabase(t *testing.T, dbs *mdb.Manager, id uint64, name any) {
	t.Helper()
	res := dbs.MustDefault().WithContext(t.Context()).Exec("UPDATE tenant SET db_name = ? WHERE tenant_id = ?", name, id)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected)
}

// useError 返回 TenantShards 的 Use 在 ctx 上的错误，并检查没有调用回调。
func useError(t *testing.T, dbs *mdb.Manager, ctx context.Context) error {
	t.Helper()
	called := false
	err := idb.New(dbs, idb.TenantShards).Use(ctx, func(*gorm.DB) error {
		called = true
		return nil
	})
	assert.False(t, called, "fn is not called without a database")
	return err
}

// TestShared 检查 NoTenant、TenantRows 都用公共库，不看 ctx 里的租户。
func TestShared(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	for _, tenancy := range []idb.Tenancy{idb.NoTenant, idb.TenantRows} {
		t.Run(tenancy.String(), func(t *testing.T) {
			db := idb.New(dbs, tenancy)
			for name, ctx := range map[string]context.Context{
				"no tenant":      t.Context(),
				"tenant 3":       idbtest.Context(t, 3),
				"unknown tenant": idbtest.Context(t, 99),
			} {
				var n int64
				require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
					return tx.Raw("SELECT COUNT(*) FROM tenant").Scan(&n).Error
				}), name)
				assert.EqualValues(t, 3, n, name)
			}
		})
	}
}

// TestShards 检查租户 1、2 用同一个业务库，3 用另一个；idb 不过滤 tenant_id，同一个库里的行都看得到。
func TestShards(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	db := idb.New(dbs, idb.TenantShards)
	addGoods(t, db, idbtest.Context(t, 1), "apple")
	addGoods(t, db, idbtest.Context(t, 2), "banana")
	addGoods(t, db, idbtest.Context(t, 3), "cherry")

	assert.Equal(t, []string{"apple", "banana"}, goodsNames(t, db, idbtest.Context(t, 1)))
	assert.Equal(t, []string{"apple", "banana"}, goodsNames(t, db, idbtest.Context(t, 2)))
	assert.Equal(t, []string{"cherry"}, goodsNames(t, db, idbtest.Context(t, 3)))

	// 直接看两个业务库的连接，确认行在 db_name 记的那个库里
	for name, want := range map[string]int64{"shop_biz_01": 2, "shop_biz_02": 1} {
		var n int64
		require.NoError(t, dbs.MustConn(idb.BusinessGroup, name).Raw("SELECT COUNT(*) FROM goods").Scan(&n).Error)
		assert.Equal(t, want, n, name)
	}
}

// TestUnknownTenant 检查认不出租户的几种情形都返回 ErrUnknownTenant，不调用回调，也不和 ErrDatabaseNotConfigured 混在一起。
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
			err := useError(t, dbs, ctx)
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
		check(t, useError(t, dbs, idbtest.Context(t, 1)), "shop_biz_99")
	})
	t.Run("missing group", func(t *testing.T) {
		dbs, _ := plain.Open(t)
		idbtest.Seed(t, dbs)
		err := useError(t, dbs, idbtest.Context(t, 1))
		check(t, err, "shop_biz_01")
		assert.ErrorIs(t, err, mdb.ErrGroupNotFound)
	})
}

// TestTenantID 检查 TenantID 只认大于 0 的整数。
func TestTenantID(t *testing.T) {
	for _, id := range []uint64{1, 1024, 1<<63 - 1} {
		got, err := idb.TenantID(idbtest.Context(t, id))
		require.NoError(t, err, id)
		assert.Equal(t, id, got)
	}

	_, err := idb.TenantID(t.Context())
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	require.ErrorIs(t, err, mtenant.ErrNotFound)

	for _, id := range []string{"0", "-1", "007", "1.5", "1a", "shop", "9223372036854775808"} {
		_, err := idb.TenantID(mtenant.WithID(t.Context(), id))
		require.ErrorIs(t, err, idb.ErrUnknownTenant, id)
		require.ErrorIs(t, err, mtenant.ErrInvalidID, id)
	}
}

// TestDatabases 检查列出的是配置里的业务库，没配 business 分组时返回错误。
func TestDatabases(t *testing.T) {
	names, err := idb.Databases(idbtest.Open(t))
	require.NoError(t, err)
	assert.Equal(t, []string{"shop_biz_01", "shop_biz_02"}, names)

	dbs, _ := plain.Open(t)
	_, err = idb.Databases(dbs)
	require.ErrorIs(t, err, mdb.ErrGroupNotFound)
}

// TestTransaction 检查公共库、业务库上的事务都是出错回滚、成功提交，回调的错误原样返回。
func TestTransaction(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx := idbtest.Context(t, 1)

	t.Run("TenantShards", func(t *testing.T) {
		db := idb.New(dbs, idb.TenantShards)
		add := func(name string, result error) error {
			return db.Transaction(ctx, func(tx *gorm.DB) error {
				if err := insertGoods(ctx, tx, name); err != nil {
					return err
				}
				return result
			})
		}
		require.Equal(t, assert.AnError, add("apple", assert.AnError))
		assert.Empty(t, goodsNames(t, db, ctx), "rolled back")
		require.NoError(t, add("banana", nil))
		assert.Equal(t, []string{"banana"}, goodsNames(t, db, ctx), "committed")
	})
	t.Run("TenantRows", func(t *testing.T) {
		db := idb.New(dbs, idb.TenantRows)
		rename := func(name string, result error) error {
			return db.Transaction(ctx, func(tx *gorm.DB) error {
				if err := tx.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", name, 1).Error; err != nil {
					return err
				}
				return result
			})
		}
		name := func() string {
			var s string
			require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
				return tx.Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&s).Error
			}))
			return s
		}
		require.Equal(t, assert.AnError, rename("changed", assert.AnError))
		assert.Equal(t, "Shop 1", name(), "rolled back")
		require.NoError(t, rename("changed", nil))
		assert.Equal(t, "changed", name(), "committed")
	})
}

// limitConns 让 dbs 的每个库最多只开一个连接，和 SQLite 项目的配置一样。
func limitConns(t *testing.T, dbs *mdb.Manager) {
	t.Helper()
	for _, group := range dbs.Groups() {
		conns, err := dbs.Conns(group)
		require.NoError(t, err)
		for _, name := range conns {
			sqlDB, err := dbs.MustConn(group, name).DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
		}
	}
}

// TestUseWithOneConnection 检查每个库只有一个连接时，几个租户同时读写不会互相等待：
// 占着业务库的连接时公共库的连接是空的，说明查完租户就还回去了。
func TestUseWithOneConnection(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	limitConns(t, dbs)
	shards, shared := idb.New(dbs, idb.TenantShards), idb.New(dbs, idb.NoTenant)

	timeout, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	errs := make([]error, 12)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			ctx := mtenant.WithID(timeout, strconv.Itoa(i%3+1))
			errs[i] = shards.Transaction(ctx, func(tx *gorm.DB) error {
				if err := insertGoods(ctx, tx, "goods "+strconv.Itoa(i)); err != nil {
					return err
				}
				return shared.Use(ctx, func(tx *gorm.DB) error {
					var n int64
					return tx.Raw("SELECT COUNT(*) FROM tenant").Scan(&n).Error
				})
			})
		})
	}
	wg.Wait()
	for i, err := range errs {
		assert.NoError(t, err, "goroutine %d", i)
	}
	assert.Len(t, goodsNames(t, shards, idbtest.Context(t, 1)), 8)
	assert.Len(t, goodsNames(t, shards, idbtest.Context(t, 3)), 4)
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
	dbs, err := mdb.New(mdb.Config{"probe": {"default": cfg}})
	require.NoError(t, err)
	defer func() { require.NoError(t, dbs.Close()) }()
	var name string
	require.NoError(t, dbs.MustConn("probe", "default").WithContext(t.Context()).Raw(query).Scan(&name).Error)
	require.NotEmpty(t, name)
	return name
}

// TestSwitchDatabases 检查几个业务库在一个连接上（db_names）时按库名切过去，SQLite 以外的项目默认是这样配的。
// 这个连接最多开一个，每次都要从上一个租户的库切走。
func TestSwitchDatabases(t *testing.T) {
	first := plain.Conn(t, "shop_biz_01")
	if first.Driver == "sqlite" {
		t.Skip("SQLite cannot switch databases, every business database has its own connection")
	}
	// 临时库的名字是随机的，建好后问数据库
	one, two := currentDatabase(t, first), currentDatabase(t, plain.Conn(t, "shop_biz_02"))
	dbs, err := mdb.New(mdb.Config{
		idb.Group: {"default": plain.Conn(t, "default")},
		idb.BusinessGroup: {
			"cluster_1": {Driver: first.Driver, DSN: first.DSN, MaxOpenConns: 10, DBNames: []string{one, two}},
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	for _, group := range []string{idb.Group, idb.BusinessGroup} {
		require.NoError(t, mmigrate.New(dbs, migrations.FS).Up(t.Context(), mmigrate.Filter{Group: group}))
	}
	idbtest.Seed(t, dbs)
	setDatabase(t, dbs, 1, one)
	setDatabase(t, dbs, 2, one)
	setDatabase(t, dbs, 3, two)
	limitConns(t, dbs)

	names, err := idb.Databases(dbs)
	require.NoError(t, err)
	assert.Equal(t, slices.Sorted(slices.Values([]string{one, two})), names)

	db := idb.New(dbs, idb.TenantShards)
	addGoods(t, db, idbtest.Context(t, 1), "apple")
	addGoods(t, db, idbtest.Context(t, 3), "cherry")
	addGoods(t, db, idbtest.Context(t, 2), "banana")
	for range 2 {
		assert.Equal(t, []string{"apple", "banana"}, goodsNames(t, db, idbtest.Context(t, 1)))
		assert.Equal(t, []string{"cherry"}, goodsNames(t, db, idbtest.Context(t, 3)))
		assert.Equal(t, []string{"apple", "banana"}, goodsNames(t, db, idbtest.Context(t, 2)))
	}

	ctx := idbtest.Context(t, 3)
	require.Equal(t, assert.AnError, db.Transaction(ctx, func(tx *gorm.DB) error {
		if err := insertGoods(ctx, tx, "durian"); err != nil {
			return err
		}
		return assert.AnError
	}))
	assert.Equal(t, []string{"cherry"}, goodsNames(t, db, ctx), "rolled back")

	// service 通过 iscope 借库，事务中的第二次读取要复用这条固定连接，不能退回连接池。
	for _, id := range []uint64{1, 3, 2, 3} {
		ctx, cancel := context.WithTimeout(iscope.WithManager(idbtest.Context(t, id), dbs), 10*time.Second)
		err := iscope.Business.Use(ctx, func(outer context.Context) error {
			before, err := iscope.DB(outer, iscope.Business)
			require.NoError(t, err)
			err = iscope.Business.Transaction(outer, func(ctx context.Context) error {
				tx, err := iscope.DB(ctx, iscope.Business)
				require.NoError(t, err)
				require.ErrorIs(t, dbs.Use(ctx, idb.BusinessGroup, one, func(*gorm.DB) error { return assert.AnError }), mdb.ErrNestedUse)
				rule := isequence.Rule{TenantID: id, Name: "order_code", PadWidth: 3}
				now := time.Now().UTC()
				require.NoError(t, isequence.Define(ctx, rule, now))
				code, err := isequence.Next(ctx, id, rule.Name, now)
				require.NoError(t, err)
				assert.Equal(t, "001", code)
				require.NoError(t, insertGoods(ctx, tx, "rollback"))
				return iscope.Business.Use(ctx, func(ctx context.Context) error {
					db, err := iscope.DB(ctx, iscope.Business)
					require.NoError(t, err)
					var names []string
					require.NoError(t, db.Raw("SELECT name FROM goods ORDER BY name").Scan(&names).Error)
					if id == 3 {
						assert.Equal(t, []string{"cherry", "rollback"}, names)
					} else {
						assert.Equal(t, []string{"apple", "banana", "rollback"}, names)
					}
					return assert.AnError
				})
			})
			after, getErr := iscope.DB(outer, iscope.Business)
			require.NoError(t, getErr)
			assert.Same(t, before.Statement.ConnPool, after.Statement.ConnPool)
			// 号段和商品必须随同一个事务回滚。
			var count int64
			require.NoError(t, after.Table("sequence").Where("tenant_id = ?", id).Count(&count).Error)
			assert.Zero(t, count)
			return err
		})
		cancel()
		require.ErrorIs(t, err, assert.AnError)
	}

	// 登记了库的连接本身不是业务库：按连接名找到它会读写到上一次切到的库
	setDatabase(t, dbs, 1, "cluster_1")
	require.ErrorIs(t, useError(t, dbs, idbtest.Context(t, 1)), idb.ErrDatabaseNotConfigured)
}
