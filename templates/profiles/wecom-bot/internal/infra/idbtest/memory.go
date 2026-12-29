package idbtest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 内存仓储的单测也要能开启真实事务
)

// MemoryDB 创建不执行迁移的内存库，供使用仓储替身的单元测试开启事务。
// 验证数据库写入和回滚时用 Open 和真实仓储。
func MemoryDB(t testing.TB) *gorm.DB {
	t.Helper()
	m, err := mdb.New(t.Context(), mdb.Config{group: {connName: {Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, m.Close()) })
	return m.MustDefault().DB()
}

// Memory 给使用仓储替身的服务测试绑定默认库。
func Memory(t testing.TB, ctx context.Context) context.Context {
	t.Helper()
	return mdb.Default.WithDB(ctx, MemoryDB(t))
}

// MemoryMiddleware 给绕过应用启动流程的 HTTP 单测绑定默认库。
func MemoryMiddleware(t testing.TB) func(http.Handler) http.Handler {
	t.Helper()
	db := MemoryDB(t)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(mdb.Default.WithDB(r.Context(), db)))
		})
	}
}
