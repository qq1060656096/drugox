package idb

import (
	"net/http"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
)

// BusinessMiddleware 只挂在访问业务库的路由上，放在登录鉴权之后。
func BusinessMiddleware(dbs *mdb.Manager, cfg BusinessConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, release, err := bindBusiness(r.Context(), dbs, cfg)
			if err != nil {
				mhttpx.WriteError(w, r, err)
				return
			}
			defer release()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
