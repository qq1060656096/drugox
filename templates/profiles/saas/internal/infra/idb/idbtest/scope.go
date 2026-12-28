package idbtest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// MemoryMiddleware 用于内存仓储的 HTTP 测试。
func MemoryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(idb.WithMemoryRepositories(r.Context())))
	})
}

// Public 在公共库作用域内执行 fn。需要事务的操作由测试单独调用 idb.Public.Transaction。
func Public(t testing.TB, dbs *mdb.Manager, fn func(context.Context)) {
	t.Helper()
	use(t, dbs, t.Context(), idb.Public, fn)
}

// Business 在指定租户的业务库作用域内执行 fn。
func Business(t testing.TB, dbs *mdb.Manager, tenantID uint64, fn func(context.Context)) {
	t.Helper()
	use(t, dbs, Context(t, tenantID), idb.Business, fn)
}

func use(t testing.TB, dbs *mdb.Manager, ctx context.Context, name idb.Database, fn func(context.Context)) {
	t.Helper()
	require.NoError(t, name.Use(idb.WithManager(ctx, dbs), func(ctx context.Context) error {
		fn(ctx)
		return nil
	}))
}
