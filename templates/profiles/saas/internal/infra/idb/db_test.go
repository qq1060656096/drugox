package idb_test

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlite"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// routingDriver 只用于验证切库会话的生命周期。每次开池得到独立的内存库。
type routingDriver struct{ sqlite.Driver }

// UseStatement 用连接级设置模拟切库，验证回调内始终使用同一个物理连接。
func (routingDriver) UseStatement(string) (string, error) { return "PRAGMA cache_size = 42", nil }

func init() { mdb.Register("idb_test", routingDriver{}) }

func memory(t *testing.T) *mdb.Manager {
	t.Helper()
	cfg := mdb.ConnConfig{Driver: "idb_test", DSN: ":memory:", MaxOpenConns: 1}
	dbs, err := mdb.New(t.Context(), mdb.Config{idb.Group: {"default": cfg}, "test": {"pinned": cfg}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dbs.Close()) })
	return dbs
}

// TestBinding 验证角色隔离、租户变化和取消信号。
func TestBinding(t *testing.T) {
	root := memory(t).MustDefault().DB()
	parent := t.Context()
	public := idb.Public.WithDB(parent, root)
	_, err := idb.Public.DB(parent)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, err = idb.Business.DB(public)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	ctx := idb.Business.WithDB(public, root)
	_, err = idb.Business.DB(ctx)
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	_, err = idb.Business.DB(mtenant.WithID(ctx, "1"))
	require.ErrorIs(t, err, idb.ErrTenantChanged)

	ctx = idb.Business.WithDB(mtenant.WithID(public, "1"), root)
	switched := mtenant.WithID(ctx, "2")
	_, err = idb.Business.DB(switched)
	require.ErrorIs(t, err, idb.ErrTenantChanged)
	db, err := idb.Public.DB(switched)
	require.NoError(t, err)
	assert.Same(t, switched, db.Statement.Context)
	db, err = idb.Business.DB(ctx)
	require.NoError(t, err)
	assert.Same(t, root.Statement.ConnPool, db.Statement.ConnPool)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = idb.Business.Transaction(canceled, func(context.Context) error { return assert.AnError })
	require.ErrorIs(t, err, context.Canceled)
}

// TestNativeTransaction 验证显式绑定的 GORM 事务不会改变父上下文，并检查错误和 panic 的回滚。
func TestNativeTransaction(t *testing.T) {
	dbs := memory(t)
	root := dbs.MustDefault().DB()
	require.NoError(t, root.Exec("CREATE TABLE item (id INTEGER)").Error)
	ctx := idb.Public.WithDB(mtenant.WithID(t.Context(), "1"), root)
	ctx = idb.Business.WithDB(ctx, root)
	rollback := errors.New("rollback")
	var child context.Context
	err := root.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		child = idb.Business.WithDB(ctx, tx)
		parentDB, err := idb.Business.DB(ctx)
		require.NoError(t, err)
		assert.Same(t, root.Statement.ConnPool, parentDB.Statement.ConnPool)
		other, err := idb.Public.DB(child)
		require.NoError(t, err)
		assert.Same(t, root.Statement.ConnPool, other.Statement.ConnPool)
		db, err := idb.Business.DB(child)
		require.NoError(t, err)
		assert.Same(t, tx.Statement.ConnPool, db.Statement.ConnPool)
		require.NoError(t, db.Exec("INSERT INTO item VALUES (1)").Error)
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	done, err := idb.Business.DB(child)
	require.NoError(t, err)
	require.ErrorIs(t, done.Exec("INSERT INTO item VALUES (2)").Error, sql.ErrTxDone)

	assert.PanicsWithValue(t, "stop", func() {
		_ = idb.Business.Transaction(ctx, func(txCtx context.Context) error {
			db, err := idb.Business.DB(txCtx)
			require.NoError(t, err)
			require.NoError(t, db.Exec("INSERT INTO item VALUES (3)").Error)
			panic("stop")
		})
	})
	var n int64
	require.NoError(t, root.Table("item").Count(&n).Error)
	assert.Zero(t, n)
}

func sqliteBusiness(dir, name string) idb.BusinessConfig {
	return idb.BusinessConfig{Driver: "sqlite", DSN: filepath.Join(dir, name+".db") + "?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate", MaxOpenConns: 1}
}

// TestDefaultConnection 检查未建表时默认库已连接，登记后仍然复用同一个池。
func TestDefaultConnection(t *testing.T) {
	dbs := memory(t)
	public := dbs.MustDefault().DB()
	cfg := sqliteBusiness(t.TempDir(), "data_1")
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	first := dbs.MustConn(idb.BusinessGroup, "data_1")
	require.NoError(t, public.Exec("CREATE TABLE business_database (name TEXT, host TEXT, port INTEGER)").Error)
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	var count int64
	require.NoError(t, public.Table("business_database").Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, public.Exec("INSERT INTO business_database (name) VALUES ('data_2'), ('data_1')").Error)
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	names, err := dbs.Conns(idb.BusinessGroup)
	require.NoError(t, err)
	require.Equal(t, []string{"data_1"}, names)
	require.Same(t, first, dbs.MustConn(idb.BusinessGroup, "data_1"))
	require.NoError(t, first.DB().Exec("CREATE TABLE first_only (id INTEGER)").Error)
	require.NoError(t, public.Exec("CREATE TABLE tenant (tenant_id INTEGER, db_name TEXT)").Error)
	require.NoError(t, public.Exec("INSERT INTO tenant VALUES (1, 'data_1'), (2, 'data_2'), (3, 'unknown')").Error)
	ctx := idb.Public.WithDB(t.Context(), public)
	for _, id := range []string{"1", "2"} {
		child, err := idb.WithBusiness(mtenant.WithID(ctx, id), dbs, cfg)
		require.NoError(t, err)
		db, err := idb.Business.DB(child)
		require.NoError(t, err)
		assert.Equal(t, id == "1", db.Migrator().HasTable("first_only"))
	}
	assert.Same(t, first, dbs.MustConn(idb.BusinessGroup, "data_1"))
	_, err = idb.WithBusiness(mtenant.WithID(ctx, "3"), dbs, cfg)
	require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
	names, err = dbs.Conns(idb.BusinessGroup)
	require.NoError(t, err)
	assert.Equal(t, []string{"data_1", "data_2"}, names)
}

// TestRegistryUnavailable 检查登记表读取失败时不会误用配置中的旧地址。
func TestRegistryUnavailable(t *testing.T) {
	dbs := memory(t)
	cfg := sqliteBusiness(t.TempDir(), "data_1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, cfg.OpenDefaultConnection(ctx, dbs), context.Canceled)
	require.NoError(t, dbs.MustDefault().DB().Exec("CREATE TABLE business_database (name TEXT)").Error)
	_, err := idb.MigrationConnections(t.Context(), dbs, migrationConfig(cfg), "")
	require.Error(t, err)
	_, err = dbs.Conns(idb.BusinessGroup)
	require.ErrorIs(t, err, mdb.ErrGroupNotFound)
}

// migrationConfig 返回配置里的 database.business：默认连接 cfg 和直连 direct。
func migrationConfig(cfg idb.BusinessConfig, direct ...string) map[string]mdb.ConnConfig {
	conns := map[string]mdb.ConnConfig{"default": mdb.ConnConfig(cfg)}
	for _, name := range direct {
		conns[name] = mdb.ConnConfig{Driver: "sqlite", DSN: ":memory:"}
	}
	return conns
}

// TestDefaultMigrationTargets 检查定向迁移只选指定库，全量迁移每库只有一个目标，规划时一个业务库都不连接。
func TestDefaultMigrationTargets(t *testing.T) {
	dbs := memory(t)
	public := dbs.MustDefault().DB()
	cfg := sqliteBusiness(t.TempDir(), "data_2")
	require.NoError(t, public.Exec("CREATE TABLE business_database (name TEXT, host TEXT, port INTEGER)").Error)
	require.NoError(t, public.Exec("INSERT INTO business_database (name) VALUES ('data_1')").Error)
	targets := func(name string, direct ...string) []string {
		t.Helper()
		conns, err := idb.MigrationConnections(t.Context(), dbs, migrationConfig(cfg, direct...), name)
		require.NoError(t, err)
		for name, conn := range conns {
			require.Contains(t, conn.DSN, name+".db")
		}
		return slices.Sorted(maps.Keys(conns))
	}
	require.Equal(t, []string{"data_1"}, targets("data_1"))
	require.Equal(t, []string{"data_1", "data_2"}, targets(""))
	require.Equal(t, []string{"data_2"}, targets("", "data_1"), "the configuration already has a connection for data_1")
	_, err := dbs.Conns(idb.BusinessGroup)
	require.ErrorIs(t, err, mdb.ErrGroupNotFound)
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	first := dbs.MustConn(idb.BusinessGroup, "data_2")
	require.NoError(t, public.Exec("INSERT INTO business_database (name, host, port) VALUES ('data_2', 'invalid', 0)").Error)
	require.ErrorIs(t, cfg.OpenDefaultConnection(t.Context(), dbs), idb.ErrDatabaseNotConfigured)
	_, err = idb.MigrationConnections(t.Context(), dbs, migrationConfig(cfg), "")
	require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
	require.NoError(t, public.Exec("UPDATE business_database SET host = NULL WHERE name = 'data_2'").Error)
	require.NoError(t, cfg.OpenDefaultConnection(t.Context(), dbs))
	require.Same(t, first, dbs.MustConn(idb.BusinessGroup, "data_2"))
	require.Equal(t, []string{"data_1", "data_2"}, targets(""))
}

// TestConcurrentFirstUse 验证同一库的两家租户并发首次访问时共用一个池。
func TestConcurrentFirstUse(t *testing.T) {
	dbs := memory(t)
	db := dbs.MustDefault().DB()
	for _, stmt := range []string{
		"CREATE TABLE tenant (tenant_id INTEGER, db_name TEXT)",
		"CREATE TABLE business_database (name TEXT, host TEXT, port INTEGER)",
		"INSERT INTO tenant VALUES (1, 'shop'), (2, 'shop'), (3, 'other')",
		"INSERT INTO business_database VALUES ('shop', NULL, NULL), ('other', 'invalid', 0)",
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	ctx := idb.Public.WithDB(t.Context(), db)
	_, err := idb.WithBusiness(mtenant.WithID(ctx, "3"), dbs, idb.BusinessConfig{})
	require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
	cfg := sqliteBusiness(t.TempDir(), "shop")
	var wg sync.WaitGroup
	var pools [16]gorm.ConnPool
	for i := range pools {
		wg.Go(func() {
			child, err := idb.WithBusiness(mtenant.WithID(ctx, []string{"1", "2"}[i%2]), dbs, cfg)
			if !assert.NoError(t, err) {
				return
			}
			handle, err := idb.Business.DB(child)
			if assert.NoError(t, err) {
				pools[i] = handle.Statement.ConnPool
			}
		})
	}
	wg.Wait()
	conn, err := dbs.Conn(idb.BusinessGroup, "shop")
	require.NoError(t, err)
	for _, pool := range pools {
		assert.Same(t, conn.DB().Statement.ConnPool, pool)
	}
	assert.NotSame(t, dbs.MustConn("test", "pinned").DB().Statement.ConnPool, pools[0])
}

// TestBusinessMiddlewareSwitch 用两个目录下的同名库模拟切换，在旧请求返回之前处理新请求。
func TestBusinessMiddlewareSwitch(t *testing.T) {
	dbs := memory(t)
	public := dbs.MustDefault().DB()
	for _, stmt := range []string{
		"CREATE TABLE tenant (tenant_id INTEGER, db_name TEXT)",
		"CREATE TABLE business_database (name TEXT, host TEXT, port INTEGER)",
		"INSERT INTO tenant VALUES (1, 'shop')",
		"INSERT INTO business_database VALUES ('shop', NULL, NULL)",
	} {
		require.NoError(t, public.Exec(stmt).Error)
	}
	ctx := idb.Public.WithDB(mtenant.WithID(t.Context(), "1"), public)
	serve := func(directory string, fn func(context.Context)) {
		t.Helper()
		cfg := sqliteBusiness(directory, "shop")
		handler := idb.BusinessMiddleware(dbs, cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fn(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))
		require.Equal(t, http.StatusNoContent, w.Code)
	}
	var old *sql.DB
	next := t.TempDir()
	serve(t.TempDir(), func(first context.Context) {
		db, err := idb.Business.DB(first)
		require.NoError(t, err)
		old, err = db.DB()
		require.NoError(t, err)
		require.NoError(t, db.Exec("CREATE TABLE item (id INTEGER)").Error)
		serve(next, func(second context.Context) {
			current, err := idb.Business.DB(second)
			require.NoError(t, err)
			assert.False(t, current.Migrator().HasTable("item"))
		})
		// 切换后才开始事务，事务也要使用这个请求最初选定的库。
		require.NoError(t, idb.Business.Transaction(first, func(txCtx context.Context) error {
			tx, err := idb.Business.DB(txCtx)
			if err != nil {
				return err
			}
			return tx.Exec("INSERT INTO item VALUES (1)").Error
		}))
	})
	require.EqualError(t, old.Ping(), "sql: database is closed")
	require.NoError(t, dbs.Ping(t.Context()))
}

// TestPinnedSession 检查共享池切库后可以直接传递会话，也可以在会话上开启事务。
func TestPinnedSession(t *testing.T) {
	conn := memory(t).MustConn("test", "pinned")
	ctx, cancel := context.WithTimeout(mtenant.WithID(t.Context(), "1"), 5*time.Second)
	defer cancel()
	read := func(ctx context.Context) error {
		db, err := idb.Business.DB(ctx)
		if err != nil {
			return err
		}
		var size int
		if err := db.Raw("PRAGMA cache_size").Scan(&size).Error; err != nil {
			return err
		}
		assert.Equal(t, 42, size)
		return nil
	}
	err := conn.DB().WithContext(ctx).Connection(func(pinned *gorm.DB) error {
		db, err := conn.Use(pinned, "shop")
		if err != nil {
			return err
		}
		child := idb.Business.WithDB(ctx, db)
		if err := read(child); err != nil {
			return err
		}
		return idb.Business.Transaction(child, read)
	})
	require.NoError(t, err)
	pool, err := conn.DB().DB()
	require.NoError(t, err)
	assert.Zero(t, pool.Stats().InUse)
}
