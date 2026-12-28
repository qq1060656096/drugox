package idbtest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 内存仓储的测试仍使用真实事务
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// Public 给 fn 传入绑定好公共库的上下文。
func Public(t testing.TB, dbs *mdb.Manager, fn func(context.Context)) {
	t.Helper()
	fn(idb.Public.WithDB(t.Context(), dbs.MustDefault().DB()))
}

// Business 通过真实的租户路由给 fn 绑定两个库。
func Business(t testing.TB, dbs *mdb.Manager, tenantID uint64, fn func(context.Context)) {
	t.Helper()
	ctx := idb.Public.WithDB(Context(t, tenantID), dbs.MustDefault().DB())
	ctx, err := idb.WithBusiness(ctx, dbs)
	require.NoError(t, err)
	fn(ctx)
}

func memoryDB(t testing.TB) *gorm.DB {
	t.Helper()
	m, err := mdb.New(mdb.Config{"test": {"memory": {Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, m.Close()) })
	return m.MustConn("test", "memory").DB()
}

// Memory 给使用内存仓储的服务测试提供真实的公共库事务。
func Memory(t testing.TB, ctx context.Context) context.Context {
	t.Helper()
	return idb.Public.WithDB(ctx, memoryDB(t))
}

// MemoryBusiness 为内存业务仓储的测试绑定租户和业务库。
func MemoryBusiness(t testing.TB, ctx context.Context) context.Context {
	t.Helper()
	return idb.Business.WithDB(mtenant.WithID(ctx, "1"), memoryDB(t))
}

// MemoryMiddleware 为使用内存仓储的 HTTP 测试绑定公共库。
func MemoryMiddleware(t testing.TB) func(http.Handler) http.Handler {
	t.Helper()
	return memoryMiddleware(t, idb.Public)
}

// MemoryBusinessMiddleware 为使用内存仓储的 HTTP 测试绑定租户和业务库。
func MemoryBusinessMiddleware(t testing.TB) func(http.Handler) http.Handler {
	return memoryMiddleware(t, idb.Business)
}

func memoryMiddleware(t testing.TB, role interface {
	WithDB(context.Context, *gorm.DB) context.Context
}) func(http.Handler) http.Handler {
	db := memoryDB(t)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if role == idb.Business {
				ctx = mtenant.WithID(ctx, "1")
			}
			next.ServeHTTP(w, r.WithContext(role.WithDB(ctx, db)))
		})
	}
}

// Middleware 给绕过 app.Boot 的路由单测绑定应用默认库。
func Middleware(dbs *mdb.Manager) func(http.Handler) http.Handler {
	db := dbs.MustDefault().DB()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(mdb.Default.WithDB(r.Context(), db)))
		})
	}
}
