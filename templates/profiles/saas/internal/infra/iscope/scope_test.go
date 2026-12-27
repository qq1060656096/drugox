package iscope_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
)

// TestMiddleware 检查入口只传入管理器，鉴权后第一次使用业务库才选库。
func TestMiddleware(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	h := iscope.Middleware(dbs)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		for _, d := range []iscope.Database{iscope.Public, iscope.Business} {
			_, err := iscope.DB(ctx, d)
			require.ErrorIs(t, err, iscope.ErrScopeNotFound)
		}
		// 鉴权中间件查公共库，随后把租户 ID 交给服务。
		require.NoError(t, iscope.Public.Use(ctx, func(ctx context.Context) error {
			_, err := iscope.DB(ctx, iscope.Public)
			return err
		}))
		ctx = mtenant.WithID(ctx, "3")
		require.NoError(t, iscope.Business.Use(ctx, func(ctx context.Context) error {
			_, err := iscope.DB(ctx, iscope.Public)
			require.ErrorIs(t, err, iscope.ErrScopeNotFound)
			db, err := iscope.DB(ctx, iscope.Business)
			require.NoError(t, err)
			assert.Same(t, dbs.MustConn(idb.BusinessGroup, "shop_biz_02").Statement.ConnPool, db.Statement.ConnPool)
			return nil
		}))
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

// TestValue 检查回调已经返回结果、提交却失败时不会把结果交给调用方。
func TestValue(t *testing.T) {
	failCommit := func(ctx context.Context, fn func(context.Context) error) error {
		require.NoError(t, fn(ctx))
		return assert.AnError
	}
	id, err := iscope.Value(t.Context(), failCommit, func(context.Context) (uint64, error) {
		return 1, nil
	})
	require.ErrorIs(t, err, assert.AnError)
	assert.Zero(t, id)
}

// TestScopeLifetime 检查作用域只在回调内可用，不会把漏传的库当成默认库。
func TestScopeLifetime(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := iscope.WithManager(t.Context(), dbs)
	ctx := mtenant.WithID(base, "1")
	_, err := iscope.DB(ctx, iscope.Public)
	require.ErrorIs(t, err, iscope.ErrScopeNotFound)
	var saved context.Context
	require.NoError(t, iscope.Business.Use(ctx, func(ctx context.Context) error {
		saved = ctx
		_, err := iscope.DB(ctx, iscope.Public)
		require.ErrorIs(t, err, iscope.ErrScopeNotFound)
		_, err = iscope.DB(mtenant.WithID(ctx, "2"), iscope.Business)
		require.ErrorIs(t, err, iscope.ErrInvalidScope, "even tenants on the same shard must not share a scope")
		require.ErrorIs(t, iscope.Business.Use(mtenant.WithID(ctx, "2"), func(context.Context) error { return assert.AnError }), iscope.ErrInvalidScope)
		return nil
	}))
	require.ErrorIs(t, iscope.Business.Use(saved, func(context.Context) error { return assert.AnError }), iscope.ErrScopeNotFound)
	_, err = iscope.DB(saved, iscope.Business)
	require.ErrorIs(t, err, iscope.ErrScopeNotFound)
	require.ErrorIs(t, iscope.Business.Use(base, func(context.Context) error { return assert.AnError }), idb.ErrUnknownTenant)
	require.NoError(t, iscope.Public.Use(base, func(ctx context.Context) error {
		// 登录查出租户后才有租户 ID，公共库本身不变。
		db, err := iscope.DB(mtenant.WithID(ctx, "3"), iscope.Public)
		require.NoError(t, err)
		id, err := idb.TenantID(db.Statement.Context)
		require.NoError(t, err)
		assert.EqualValues(t, 3, id)
		return nil
	}))
}

// TestTwoDatabases 检查两个库只有指定的一个参与事务，公共库只有一个连接时也能完成选库。
func TestTwoDatabases(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	pool, err := dbs.MustDefault().DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	base := iscope.WithManager(t.Context(), dbs)
	ctx, cancel := context.WithTimeout(mtenant.WithID(base, "1"), 10*time.Second)
	defer cancel()
	for _, name := range []iscope.Database{iscope.Public, iscope.Business} {
		t.Run(string(name), func(t *testing.T) {
			other := iscope.Business
			if name == iscope.Business {
				other = iscope.Public
			}
			err := other.Use(ctx, func(ctx context.Context) error {
				return name.Transaction(ctx, func(ctx context.Context) error {
					public, err := iscope.DB(ctx, iscope.Public)
					require.NoError(t, err)
					business, err := iscope.DB(ctx, iscope.Business)
					require.NoError(t, err)
					require.NoError(t, public.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", name, 1).Error)
					now := time.Now().UTC()
					require.NoError(t, business.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, name, now, now).Error)
					return assert.AnError
				})
			})
			require.ErrorIs(t, err, assert.AnError)
			var count int64
			require.NoError(t, dbs.MustDefault().WithContext(ctx).Raw("SELECT COUNT(*) FROM tenant WHERE name = ?", name).Scan(&count).Error)
			assert.Equal(t, name != iscope.Public, count == 1)
			require.NoError(t, dbs.MustConn(idb.BusinessGroup, "shop_biz_01").WithContext(ctx).Raw("SELECT COUNT(*) FROM goods WHERE name = ?", name).Scan(&count).Error)
			assert.Equal(t, name != iscope.Business, count == 1)
		})
	}
}

// TestNestedScope 检查内层复用外层已借的库，事务结束后外层仍然可用。
func TestNestedScope(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := iscope.WithManager(t.Context(), dbs)
	ctx := mtenant.WithID(base, "1")
	require.NoError(t, iscope.Public.Use(ctx, func(outer context.Context) error {
		var saved context.Context
		fail := func(context.Context) error { return assert.AnError }
		require.ErrorIs(t, iscope.Business.Transaction(outer, fail), assert.AnError)
		require.NoError(t, iscope.Public.Transaction(outer, func(ctx context.Context) error {
			saved = ctx
			require.ErrorIs(t, iscope.Public.Transaction(ctx, fail), iscope.ErrInvalidScope)
			require.ErrorIs(t, iscope.Business.Transaction(ctx, fail), iscope.ErrInvalidScope)
			require.ErrorIs(t, iscope.Business.Use(ctx, fail), iscope.ErrInvalidScope, "must not wait for the public pool")
			db, err := iscope.DB(ctx, iscope.Public)
			require.NoError(t, err)
			return iscope.Public.Use(ctx, func(inner context.Context) error {
				tx, err := iscope.DB(inner, iscope.Public)
				require.NoError(t, err)
				assert.Same(t, db.Statement.ConnPool, tx.Statement.ConnPool)
				return tx.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", "changed", 1).Error
			})
		}))
		_, err := iscope.DB(saved, iscope.Public)
		require.ErrorIs(t, err, iscope.ErrScopeNotFound)
		db, err := iscope.DB(outer, iscope.Public)
		require.NoError(t, err)
		var name string
		require.NoError(t, db.Raw("SELECT name FROM tenant WHERE tenant_id = ?", 1).Scan(&name).Error)
		assert.Equal(t, "changed", name)
		return nil
	}))
}

// TestScopePanic 检查回调发生 panic 时事务回滚，留在外面的 ctx 也取不到库。
func TestScopePanic(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := iscope.WithManager(t.Context(), dbs)
	var saved context.Context
	require.PanicsWithValue(t, assert.AnError, func() {
		_ = iscope.Public.Transaction(base, func(ctx context.Context) error {
			saved = ctx
			db, err := iscope.DB(ctx, iscope.Public)
			require.NoError(t, err)
			require.NoError(t, db.Exec("UPDATE tenant SET name = ? WHERE tenant_id = ?", "unfinished", 1).Error)
			panic(assert.AnError)
		})
	})
	_, err := iscope.DB(saved, iscope.Public)
	require.ErrorIs(t, err, iscope.ErrScopeNotFound)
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
	require.ErrorIs(t, iscope.Public.Use(t.Context(), fail), iscope.ErrManagerNotFound)
	require.ErrorIs(t, iscope.Business.Transaction(t.Context(), fail), iscope.ErrManagerNotFound)
	require.ErrorIs(t, iscope.Database("other").Use(t.Context(), fail), iscope.ErrInvalidScope)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, iscope.Public.Use(ctx, fail), context.Canceled)
}

// TestReuse 检查业务库在嵌套调用中只选一次，事务结束后恢复外层句柄。
func TestReuse(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx := iscope.WithManager(idbtest.Context(t, 1), dbs)
	require.NoError(t, iscope.Business.Use(ctx, func(outer context.Context) error {
		db, err := iscope.DB(outer, iscope.Business)
		require.NoError(t, err)
		// 路由变更只对下一次借用生效。再次选库会错误地切到另一个库。
		require.NoError(t, dbs.MustDefault().WithContext(outer).Exec("UPDATE tenant SET db_name = ? WHERE tenant_id = ?", "shop_biz_02", 1).Error)
		require.NoError(t, iscope.Business.Use(outer, func(inner context.Context) error {
			again, err := iscope.DB(inner, iscope.Business)
			require.NoError(t, err)
			assert.Same(t, db.Statement.ConnPool, again.Statement.ConnPool)
			return nil
		}))
		require.NoError(t, iscope.Business.Transaction(outer, func(txCtx context.Context) error {
			tx, err := iscope.DB(txCtx, iscope.Business)
			require.NoError(t, err)
			require.NotSame(t, db.Statement.ConnPool, tx.Statement.ConnPool)
			return iscope.Business.Use(txCtx, func(inner context.Context) error {
				again, err := iscope.DB(inner, iscope.Business)
				require.NoError(t, err)
				assert.Same(t, tx.Statement.ConnPool, again.Statement.ConnPool)
				now := time.Now().UTC()
				return again.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, "first", now, now).Error
			})
		}))
		after, err := iscope.DB(outer, iscope.Business)
		require.NoError(t, err)
		assert.Same(t, db.Statement.ConnPool, after.Statement.ConnPool)
		var n int64
		require.NoError(t, after.Table("goods").Count(&n).Error)
		assert.EqualValues(t, 1, n)
		return nil
	}))
	// 租户路由虽然已经改变，事务仍然写入最初借到的库。
	var count int64
	require.NoError(t, dbs.MustConn(idb.BusinessGroup, "shop_biz_01").WithContext(ctx).
		Table("goods").Where("name = ?", "first").Count(&count).Error)
	assert.EqualValues(t, 1, count)
	require.NoError(t, iscope.Business.Use(ctx, func(ctx context.Context) error {
		db, err := iscope.DB(ctx, iscope.Business)
		require.NoError(t, err)
		var n int64
		require.NoError(t, db.Table("goods").Count(&n).Error)
		assert.Zero(t, n)
		return nil
	}))
}

// TestRecheck 检查发生写入冲突时，复查使用同一个库和已回滚的数据。
func TestRecheck(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	base := iscope.WithManager(t.Context(), dbs)
	ctx := mtenant.WithID(base, "1")
	var original, checked context.Context
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		return iscope.Business.Transaction(ctx, func(ctx context.Context) error {
			original = ctx
			db, err := iscope.DB(ctx, iscope.Business)
			require.NoError(t, err)
			now := time.Now().UTC()
			require.NoError(t, db.Exec("INSERT INTO goods (tenant_id, name, created_at, updated_at) VALUES (?, ?, ?, ?)", 1, "pending", now, now).Error)
			return iscope.Recheck(ctx, assert.AnError, func(ctx context.Context) error {
				checked = ctx
				_, err := iscope.DB(ctx, iscope.Public)
				require.NoError(t, err)
				_, err = iscope.DB(original, iscope.Business)
				require.ErrorIs(t, err, iscope.ErrScopeNotFound)
				_, err = iscope.DB(original, iscope.Public)
				require.ErrorIs(t, err, iscope.ErrScopeNotFound)
				db, err := iscope.DB(ctx, iscope.Business)
				require.NoError(t, err)
				var n int64
				require.NoError(t, db.Raw("SELECT COUNT(*) FROM goods WHERE tenant_id = ? AND name = ?", 1, "pending").Scan(&n).Error)
				assert.Zero(t, n)
				return nil
			})
		})
	})
	require.ErrorIs(t, err, assert.AnError)
	require.NotNil(t, checked)
	_, err = iscope.DB(checked, iscope.Business)
	require.ErrorIs(t, err, iscope.ErrScopeNotFound)
}
