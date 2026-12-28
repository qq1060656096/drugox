package idb_test

import (
	"context"
	"database/sql"
	"errors"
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

// routingDriver 只用于验证派生连接的生命周期。每次开池得到独立的内存库。
type routingDriver struct{ sqlite.Driver }

func (routingDriver) DSNWithDatabase(string, string) (string, error) { return ":memory:", nil }

// UseStatement 用连接级设置模拟切库，验证回调内始终使用同一个物理连接。
func (routingDriver) UseStatement(string) (string, error) { return "PRAGMA cache_size = 42", nil }

func init() { mdb.Register("idb_test", routingDriver{}) }

func memory(t *testing.T) *mdb.Manager {
	t.Helper()
	cfg := mdb.ConnConfig{Driver: "idb_test", DSN: ":memory:", MaxOpenConns: 1}
	dbs, err := mdb.New(mdb.Config{idb.Group: {"default": cfg}, "cluster": {"source": cfg}})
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

// TestConcurrentFirstUse 验证同一库的两家租户并发首次访问时共用一个池。
func TestConcurrentFirstUse(t *testing.T) {
	dbs := memory(t)
	db := dbs.MustDefault().DB()
	for _, stmt := range []string{
		"CREATE TABLE tenant (tenant_id INTEGER, db_name TEXT)",
		"CREATE TABLE business_database (name TEXT, connection_name TEXT)",
		"INSERT INTO tenant VALUES (1, 'shop'), (2, 'shop'), (3, 'other')",
		"INSERT INTO business_database VALUES ('shop', 'source'), ('other', 'missing')",
	} {
		require.NoError(t, db.Exec(stmt).Error)
	}
	ctx := idb.Public.WithDB(t.Context(), db)
	_, err := idb.WithBusiness(mtenant.WithID(ctx, "3"), dbs)
	require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
	var wg sync.WaitGroup
	var pools [16]gorm.ConnPool
	for i := range pools {
		wg.Go(func() {
			child, err := idb.WithBusiness(mtenant.WithID(ctx, []string{"1", "2"}[i%2]), dbs)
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
	assert.NotSame(t, dbs.MustConn("cluster", "source").DB().Statement.ConnPool, pools[0])
}

// TestPinnedSession 检查共享池切库后可以直接传递会话，也可以在会话上开启事务。
func TestPinnedSession(t *testing.T) {
	conn := memory(t).MustConn("cluster", "source")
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
