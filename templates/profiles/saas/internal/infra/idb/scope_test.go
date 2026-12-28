package idb_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
)

// TestMiddleware 检查入口只传入管理器，鉴权后第一次使用业务库才选库。
func TestMiddleware(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	h := idb.Middleware(dbs)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		for _, d := range []idb.Database{idb.Public, idb.Business} {
			_, err := d.DB(ctx)
			require.ErrorIs(t, err, idb.ErrScopeNotFound)
		}
		// 鉴权中间件查公共库，随后把租户 ID 交给服务。
		public, releasePublic, err := idb.Public.WithDB(ctx)
		require.NoError(t, err)
		defer releasePublic()
		_, err = idb.Public.DB(public)
		require.NoError(t, err)
		releasePublic()
		ctx = mtenant.WithID(ctx, "3")
		ctx, releaseBusiness, err := idb.Business.WithDB(ctx)
		require.NoError(t, err)
		defer releaseBusiness()
		_, err = idb.Public.DB(ctx)
		require.ErrorIs(t, err, idb.ErrScopeNotFound)
		db, err := idb.Business.DB(ctx)
		require.NoError(t, err)
		pool, err := dbs.MustConn(idb.BusinessGroup, "shop_biz_02").DB()
		require.NoError(t, err)
		assert.Equal(t, 1, pool.Stats().InUse)
		var n int64
		require.NoError(t, db.Table("goods").Count(&n).Error)
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

// TestScopeLifetime 检查归还后上下文失效，不会把漏传的库当成默认库。
func TestScopeLifetime(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := idb.WithManager(t.Context(), dbs)
	ctx := mtenant.WithID(base, "1")
	_, err := idb.Public.DB(ctx)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	saved, releaseBusiness, err := idb.Business.WithDB(ctx)
	require.NoError(t, err)
	defer releaseBusiness()
	_, err = idb.Public.DB(saved)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	changed := mtenant.WithID(saved, "2")
	_, err = idb.Business.DB(changed)
	require.ErrorIs(t, err, idb.ErrInvalidScope, "even tenants on the same shard must not share a scope")
	_, _, err = idb.Business.WithDB(changed)
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	releaseBusiness()
	_, _, err = idb.Business.WithDB(saved)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	_, err = idb.Business.DB(saved)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	_, _, err = idb.Business.WithDB(base)
	require.ErrorIs(t, err, idb.ErrUnknownTenant)
	ctx, releasePublic, err := idb.Public.WithDB(base)
	require.NoError(t, err)
	defer releasePublic()
	// 登录查出租户后才有租户 ID，公共库本身不变。
	db, err := idb.Public.DB(mtenant.WithID(ctx, "3"))
	require.NoError(t, err)
	id, err := idb.TenantID(db.Statement.Context)
	require.NoError(t, err)
	assert.EqualValues(t, 3, id)
}

// TestTwoDatabases 检查两个库只有指定的一个参与事务，公共库只有一个连接时也能完成选库。
func TestTwoDatabases(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	pool, err := dbs.MustDefault().DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	base := idb.WithManager(t.Context(), dbs)
	ctx, cancel := context.WithTimeout(mtenant.WithID(base, "1"), 10*time.Second)
	defer cancel()
	for _, name := range []idb.Database{idb.Public, idb.Business} {
		t.Run(string(name), func(t *testing.T) {
			other := idb.Business
			if name == idb.Business {
				other = idb.Public
			}
			bound, release, err := other.WithDB(ctx)
			require.NoError(t, err)
			defer release()
			err = name.Transaction(bound, func(ctx context.Context) error {
				public, err := idb.Public.DB(ctx)
				require.NoError(t, err)
				business, err := idb.Business.DB(ctx)
				require.NoError(t, err)
				require.NoError(t, public.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", name, 1).Error)
				now := time.Now().UTC()
				require.NoError(t, business.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, name, now, now).Error)
				return assert.AnError
			})
			release()
			require.ErrorIs(t, err, assert.AnError)
			var count int64
			require.NoError(t, dbs.MustDefault().WithContext(ctx).Raw("SELECT COUNT(*) FROM tenant WHERE name = ?", name).Scan(&count).Error)
			assert.Equal(t, name != idb.Public, count == 1)
			require.NoError(t, dbs.MustConn(idb.BusinessGroup, "shop_biz_01").WithContext(ctx).Raw("SELECT COUNT(*) FROM goods WHERE name = ?", name).Scan(&count).Error)
			assert.Equal(t, name != idb.Business, count == 1)
		})
	}
}

// TestNestedScope 检查内层复用外层已借的库，事务结束后外层仍然可用。
func TestNestedScope(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := idb.WithManager(t.Context(), dbs)
	ctx := mtenant.WithID(base, "1")
	outer, release, err := idb.Public.WithDB(ctx)
	require.NoError(t, err)
	defer release()
	var saved context.Context
	fail := func(context.Context) error { return assert.AnError }
	require.ErrorIs(t, idb.Business.Transaction(outer, fail), assert.AnError)
	require.NoError(t, idb.Public.Transaction(outer, func(ctx context.Context) error {
		saved = ctx
		require.ErrorIs(t, idb.Public.Transaction(ctx, fail), idb.ErrInvalidScope)
		require.ErrorIs(t, idb.Business.Transaction(ctx, fail), idb.ErrInvalidScope)
		_, _, err := idb.Business.WithDB(ctx)
		require.ErrorIs(t, err, idb.ErrInvalidScope, "must not wait for the public pool")
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		inner, release, err := idb.Public.WithDB(ctx)
		require.NoError(t, err)
		defer release()
		tx, err := idb.Public.DB(inner)
		require.NoError(t, err)
		assert.Same(t, db.Statement.ConnPool, tx.Statement.ConnPool)
		return tx.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", "changed", 1).Error
	}))
	_, err = idb.Public.DB(saved)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	db, err := idb.Public.DB(outer)
	require.NoError(t, err)
	var name string
	require.NoError(t, db.Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&name).Error)
	assert.Equal(t, "changed", name)
}

// TestScopePanic 检查回调发生 panic 时事务回滚、连接归还，留在外面的 ctx 也取不到库。
func TestScopePanic(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := idb.WithManager(t.Context(), dbs)
	var saved context.Context
	require.PanicsWithValue(t, assert.AnError, func() {
		_ = idb.Public.Transaction(base, func(ctx context.Context) error {
			saved = ctx
			db, err := idb.Public.DB(ctx)
			require.NoError(t, err)
			require.NoError(t, db.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", "unfinished", 1).Error)
			panic(assert.AnError)
		})
	})
	_, err := idb.Public.DB(saved)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	pool, err := dbs.MustDefault().DB()
	require.NoError(t, err)
	require.Zero(t, pool.Stats().InUse)
	var name string
	require.NoError(t, dbs.MustDefault().Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&name).Error)
	assert.NotEqual(t, "unfinished", name)
}

// TestScopeErrors 检查漏传管理器、无效角色和取消的请求不会进入回调。
func TestScopeErrors(t *testing.T) {
	fail := func(context.Context) error {
		t.Fatal("callback should not run")
		return nil
	}
	_, _, err := idb.Public.WithDB(t.Context())
	require.ErrorIs(t, err, idb.ErrManagerNotFound)
	require.ErrorIs(t, idb.Business.Transaction(t.Context(), fail), idb.ErrManagerNotFound)
	_, _, err = idb.Database("other").WithDB(t.Context())
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = idb.Public.WithDB(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

// TestReuse 检查业务库在嵌套调用中只选一次，事务结束后恢复外层句柄。
func TestReuse(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx := idb.WithManager(idbtest.Context(t, 1), dbs)
	outer, release, err := idb.Business.WithDB(ctx)
	require.NoError(t, err)
	defer release()
	db, err := idb.Business.DB(outer)
	require.NoError(t, err)
	// 路由变更只对下一次借用生效。再次选库会错误地切到另一个库。
	require.NoError(t, dbs.MustDefault().WithContext(outer).Exec("UPDATE tenant SET db_name = ? WHERE tenant_id = ?", "shop_biz_02", 1).Error)
	inner, releaseInner, err := idb.Business.WithDB(outer)
	require.NoError(t, err)
	defer releaseInner()
	again, err := idb.Business.DB(inner)
	require.NoError(t, err)
	assert.Same(t, db.Statement.ConnPool, again.Statement.ConnPool)
	releaseInner()
	require.NoError(t, idb.Business.Transaction(outer, func(txCtx context.Context) error {
		tx, err := idb.Business.DB(txCtx)
		require.NoError(t, err)
		require.NotSame(t, db.Statement.ConnPool, tx.Statement.ConnPool)
		inner, release, err := idb.Business.WithDB(txCtx)
		require.NoError(t, err)
		defer release()
		again, err := idb.Business.DB(inner)
		require.NoError(t, err)
		assert.Same(t, tx.Statement.ConnPool, again.Statement.ConnPool)
		now := time.Now().UTC()
		return again.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, "first", now, now).Error
	}))
	after, err := idb.Business.DB(outer)
	require.NoError(t, err)
	assert.Same(t, db.Statement.ConnPool, after.Statement.ConnPool)
	var n int64
	require.NoError(t, after.Table("goods").Count(&n).Error)
	assert.EqualValues(t, 1, n)
	release()
	// 租户路由虽然已经改变，事务仍然写入最初借到的库。
	var count int64
	require.NoError(t, dbs.MustConn(idb.BusinessGroup, "shop_biz_01").WithContext(ctx).
		Table("goods").Where("name = ?", "first").Count(&count).Error)
	assert.EqualValues(t, 1, count)
	ctx, release, err = idb.Business.WithDB(ctx)
	require.NoError(t, err)
	defer release()
	db, err = idb.Business.DB(ctx)
	require.NoError(t, err)
	require.NoError(t, db.Table("goods").Count(&n).Error)
	assert.Zero(t, n)
}

// TestRecheck 检查发生写入冲突时，复查使用同一个库和已回滚的数据。
func TestRecheck(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := idb.WithManager(t.Context(), dbs)
	ctx := mtenant.WithID(base, "1")
	var original, checked context.Context
	ctx, release, err := idb.Public.WithDB(ctx)
	require.NoError(t, err)
	defer release()
	err = idb.Business.Transaction(ctx, func(ctx context.Context) error {
		original = ctx
		db, err := idb.Business.DB(ctx)
		require.NoError(t, err)
		now := time.Now().UTC()
		require.NoError(t, db.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, "pending", now, now).Error)
		return idb.Recheck(ctx, assert.AnError, func(ctx context.Context) error {
			checked = ctx
			_, err := idb.Public.DB(ctx)
			require.NoError(t, err)
			_, err = idb.Business.DB(original)
			require.ErrorIs(t, err, idb.ErrScopeNotFound)
			_, err = idb.Public.DB(original)
			require.ErrorIs(t, err, idb.ErrScopeNotFound)
			db, err := idb.Business.DB(ctx)
			require.NoError(t, err)
			var n int64
			require.NoError(t, db.Raw("SELECT COUNT(*) FROM goods WHERE tenant_id = ? AND name = ?", 1, "pending").Scan(&n).Error)
			assert.Zero(t, n)
			return nil
		})
	})
	require.ErrorIs(t, err, assert.AnError)
	require.NotNil(t, checked)
	_, err = idb.Business.DB(checked)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
}

// TestWithDB 检查固定连接只由借用者归还，派生上下文保留截止时间和租户。
func TestWithDB(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	limitConns(t, dbs)
	base, cancel := context.WithTimeout(idb.WithManager(idbtest.Context(t, 1), dbs), 5*time.Second)
	defer cancel()
	public, releasePublic, err := idb.Public.WithDB(base)
	require.NoError(t, err)
	defer releasePublic()
	pool, err := dbs.MustDefault().DB()
	require.NoError(t, err)
	require.Equal(t, 1, pool.Stats().InUse)
	ctx, releaseBusiness, err := idb.Business.WithDB(public)
	require.NoError(t, err)
	defer releaseBusiness()
	_, err = idb.Business.DB(public)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	db, err := idb.Business.DB(ctx)
	require.NoError(t, err)
	t.Run("reuse business connection", func(t *testing.T) {
		inner, releaseBusiness, err := idb.Business.WithDB(ctx)
		require.NoError(t, err)
		releaseBusiness()
		again, err := idb.Business.DB(inner)
		require.NoError(t, err)
		assert.Same(t, db, again)
	})
	child, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	scoped, err := idb.Business.DB(child)
	require.NoError(t, err)
	assert.Same(t, child, scoped.Statement.Context)
	assert.Same(t, db.Statement.ConnPool, scoped.Statement.ConnPool)
	stop()
	_, err = idb.Business.DB(child)
	require.ErrorIs(t, err, context.Canceled)
	_, _, err = idb.Business.WithDB(mtenant.WithID(ctx, "2"))
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	releaseBusiness()
	releaseBusiness()
	_, err = idb.Business.DB(ctx)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	assert.Equal(t, 1, pool.Stats().InUse)
	releasePublic()
	assert.Zero(t, pool.Stats().InUse)
}

// TestWithDBName 检查平台任务只用已配置的库，两个子上下文各自管理连接。
func TestWithDBName(t *testing.T) {
	dbs := idbtest.Open(t)
	base := idb.WithManager(t.Context(), dbs)
	_, _, err := idb.Public.WithDBName(base, "shop_biz_01")
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	for _, name := range []string{"", "default", "shop_biz_99"} {
		_, _, err := idb.Business.WithDBName(base, name)
		require.ErrorIs(t, err, idb.ErrDatabaseNotConfigured)
	}
	two, releaseBusiness, err := idb.Business.WithDBName(base, "shop_biz_02")
	require.NoError(t, err)
	defer releaseBusiness()
	t.Run("independent business connection", func(t *testing.T) {
		one, releaseBusiness, err := idb.Business.WithDBName(base, "shop_biz_01")
		require.NoError(t, err)
		defer releaseBusiness()
		_, err = idb.TenantID(one)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = idb.Business.DB(mtenant.WithID(one, "1"))
		require.ErrorIs(t, err, idb.ErrInvalidScope)
		{
			_, releaseBusiness, err := idb.Business.WithDBName(one, "shop_biz_01")
			require.NoError(t, err)
			releaseBusiness()
		}
		require.NoError(t, idb.Business.Transaction(one, func(ctx context.Context) error {
			_, _, err := idb.Business.WithDBName(ctx, "shop_biz_02")
			require.ErrorIs(t, err, idb.ErrInvalidScope)
			return nil
		}))
		releaseBusiness()
		_, err = idb.Business.DB(one)
		require.ErrorIs(t, err, idb.ErrScopeNotFound)
	})
	db, err := idb.Business.DB(two)
	require.NoError(t, err)
	var n int64
	require.NoError(t, db.Table("goods").Count(&n).Error)
}

// TestWithTx 检查显式事务上下文不能跨库、跨事务复用，释放时回滚未结束的事务。
func TestWithTx(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx, releasePublic, err := idb.Public.WithDB(idb.WithManager(idbtest.Context(t, 1), dbs))
	require.NoError(t, err)
	defer releasePublic()
	ctx, releaseBusiness, err := idb.Business.WithDB(ctx)
	require.NoError(t, err)
	defer releaseBusiness()
	db, err := idb.Public.DB(ctx)
	require.NoError(t, err)
	_, err = idb.Public.WithTx(ctx, db)
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	_, err = idb.Business.WithTx(ctx, tx)
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	txCtx, err := idb.Public.WithTx(ctx, tx)
	require.NoError(t, err)
	for _, c := range []context.Context{ctx, txCtx} {
		role, err := idb.TransactionDatabase(c)
		require.NoError(t, err)
		assert.Equal(t, idb.Public, role)
		bound, err := idb.Public.DB(c)
		require.NoError(t, err)
		assert.Same(t, tx.Statement.ConnPool, bound.Statement.ConnPool)
		require.ErrorIs(t, idb.Public.Transaction(c, func(context.Context) error { return nil }), idb.ErrInvalidScope)
	}
	require.NoError(t, tx.Commit().Error)
	next := db.Begin()
	require.NoError(t, next.Error)
	_, err = idb.Public.DB(txCtx)
	require.ErrorIs(t, err, idb.ErrScopeNotFound)
	_, err = idb.Public.WithTx(ctx, tx)
	require.ErrorIs(t, err, idb.ErrInvalidScope)
	require.NoError(t, next.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", "unfinished", 1).Error)
	releasePublic()
	pool, err := dbs.MustDefault().DB()
	require.NoError(t, err)
	assert.Zero(t, pool.Stats().InUse)
	var name string
	require.NoError(t, dbs.MustDefault().Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&name).Error)
	assert.Equal(t, "Shop 1", name)
}

// TestGormRecheck 检查仓储使用同一个 Recheck 时，GORM 回滚后才能查询写入冲突的原因。
func TestGormRecheck(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx := idb.WithManager(t.Context(), dbs)
	ctx, release, err := idb.Public.WithDB(ctx)
	require.NoError(t, err)
	defer release()
	db, err := idb.Public.DB(ctx)
	require.NoError(t, err)
	cause := errors.New("name taken")
	err = db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", "pending", 1).Error)
		return idb.Recheck(ctx, assert.AnError, func(ctx context.Context) error {
			again, err := idb.Public.DB(ctx)
			require.NoError(t, err)
			assert.Same(t, db.Statement.ConnPool, again.Statement.ConnPool)
			var name string
			require.NoError(t, again.Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&name).Error)
			assert.Equal(t, "Shop 1", name)
			return cause
		})
	})
	require.ErrorIs(t, err, cause)
	assert.EqualError(t, err, cause.Error())
}

// TestReleaseOwnership 检查中间件只传管理器，显式借库由调用方归还，回调借库在 panic 后也归还。
func TestReleaseOwnership(t *testing.T) {
	dbs := idbtest.Open(t)
	pool, err := dbs.MustDefault().DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	var release func()
	handler := idb.Middleware(dbs)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, release, err = idb.Public.WithDB(r.Context())
		require.NoError(t, err)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	defer release()
	assert.Equal(t, 1, pool.Stats().InUse)
	release()
	assert.Zero(t, pool.Stats().InUse)

	idbtest.Seed(t, dbs)
	ctx := idb.WithManager(idbtest.Context(t, 1), dbs)
	business, err := dbs.MustConn(idb.BusinessGroup, "shop_biz_01").DB()
	require.NoError(t, err)
	require.PanicsWithValue(t, assert.AnError, func() {
		_, release, err := idb.Business.WithDB(ctx)
		require.NoError(t, err)
		defer release()
		assert.Equal(t, 1, business.Stats().InUse)
		panic(assert.AnError)
	})
	assert.Zero(t, business.Stats().InUse)
}
