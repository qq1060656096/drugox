package iscope

import (
	"context"
	"net/http"

	"github.com/qq1060656096/drugox/mdb"
)

type managerKey struct{}

// WithManager 给命令、任务等入口传入数据库管理器，使用数据库时才选库。
func WithManager(ctx context.Context, dbs *mdb.Manager) context.Context {
	return context.WithValue(ctx, managerKey{}, dbs)
}

// Middleware 在鉴权等需要读库的中间件之前挂载，只传递管理器，不借连接。
func Middleware(dbs *mdb.Manager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(WithManager(r.Context(), dbs)))
		})
	}
}

type memoryRepositories struct{}

// WithMemoryRepositories 供使用内存仓储的单元测试调用。回调照常执行，DB 仍会拒绝取库。
func WithMemoryRepositories(ctx context.Context) context.Context {
	return context.WithValue(ctx, managerKey{}, memoryRepositories{})
}
