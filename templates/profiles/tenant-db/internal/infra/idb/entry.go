package idb

import (
	"context"
	"errors"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mqueue"
)

// Middleware 在应用解析租户后，只为本模块的路由选库。
func (t Tenancy) Middleware(dbs *mdb.Manager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, err := t.Bind(r.Context(), dbs)
			if err != nil {
				if errors.Is(err, ErrUnknownTenant) {
					err = mhttpx.BadRequest(TenantMessage(r.Context(), err))
				}
				mhttpx.WriteError(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// Command 在执行命令时读取租户参数并选库，此时应用已启动。
func (t Tenancy) Command(a *app.App) func(*cobra.Command) (context.Context, error) {
	return func(cmd *cobra.Command) (context.Context, error) {
		ctx, err := CommandContext(cmd)
		if err != nil {
			return nil, err
		}
		child, err := t.Bind(ctx, a.DB)
		if errors.Is(err, ErrUnknownTenant) {
			return nil, errors.New(TenantMessage(ctx, err))
		}
		return child, err
	}
}

// Consumer 在队列恢复消息的租户身份后选库。无法识别的租户无需重试。
func (t Tenancy) Consumer(dbs *mdb.Manager, handler mqueue.Handler) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.TopicMessage) error {
		child, err := t.Bind(ctx, dbs)
		if errors.Is(err, ErrUnknownTenant) {
			return mqueue.Permanent(err)
		}
		if err != nil {
			return err
		}
		return handler(child, msg)
	}
}
