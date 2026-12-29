package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mtenant"
)

// allMethods 是 405 响应的 Allow 头要检查的请求方法。
var allMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
	http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace,
}

// newRouter 创建根路由：全局中间件 middlewares（Options.Middlewares）、自带的中间件、404/405、/healthz、/readyz；
// tc 不为 nil 时，给模块用的 a.Router 再加上租户中间件（健康检查不需要租户）。
//
// 中间件顺序：middlewares → RequestID → 语言协商 → AccessLog → Recoverer → ErrorLog → Timeout（request_timeout > 0）→ 租户。
// 语言协商放在 Recoverer 前面，panic 返回的 500 也能用协商出的语言。访问日志、panic 和 WriteError 记的错误都用 http 通道。
func (a *App) newRouter(middlewares []func(http.Handler) http.Handler, tc *mtenant.Config) error {
	httpLog := a.Log.Channel("http")
	mux := chi.NewRouter()
	mux.Use(middlewares...)
	mux.Use(mhttpx.RequestID, a.Lang.Middleware, mhttpx.AccessLog(httpLog), mhttpx.Recoverer(httpLog), mhttpx.ErrorLog(httpLog))
	if a.http.RequestTimeout > 0 {
		mux.Use(mhttpx.Timeout(a.http.RequestTimeout))
	}
	// 先设置 404/405，之后挂载的子路由会继承它们
	mux.NotFound(func(w http.ResponseWriter, r *http.Request) {
		mhttpx.WriteProblem(w, r, mhttpx.Problem{Status: http.StatusNotFound})
	})
	mux.MethodNotAllowed(a.methodNotAllowed)

	// /healthz 只要进程活着就返回 200；/readyz 检查依赖的服务
	mux.Method(http.MethodGet, "/healthz", mhttpx.Health(nil))
	ready := make(map[string]mhttpx.Check)
	if a.DB != nil {
		ready["database"] = a.DB.Ping
	}
	if a.Redis != nil {
		ready["redis"] = a.Redis.Ping
	}
	mux.Method(http.MethodGet, "/readyz", mhttpx.Health(ready))

	a.mux, a.Router = mux, mux
	if a.DB != nil {
		a.Router = mux.With(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(a.withDefault(r.Context())))
			})
		})
	}
	if tc == nil {
		return nil
	}
	resolvers, err := mtenant.FromConfig(*tc)
	if err != nil {
		return err
	}
	a.Router = a.Router.With(mtenant.Middleware(resolvers,
		mtenant.Required(tc.Required),
		mtenant.OnError(tenantError),
		mtenant.OnResolved(func(ctx context.Context, id string) context.Context {
			return mhttpx.WithLogAttrs(ctx, slog.String(mtenant.Key, id))
		}),
	))
	return nil
}

// methodNotAllowed 返回 405 Problem，并按 RFC 9110 在 Allow 头里列出这个路径支持的方法。
func (a *App) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	path := r.URL.RawPath
	if path == "" {
		path = r.URL.Path
	}
	var allow []string
	for _, m := range allMethods {
		if a.mux.Match(chi.NewRouteContext(), m, path) {
			allow = append(allow, m)
		}
	}
	w.Header().Set("Allow", strings.Join(allow, ", "))
	mhttpx.WriteProblem(w, r, mhttpx.Problem{Status: http.StatusMethodNotAllowed})
}

// tenantError 把租户识别失败写成 400 Problem：没有租户时是 "Missing tenant"，其他是 "Invalid tenant ID"，
// 原因只写日志。
func tenantError(w http.ResponseWriter, r *http.Request, err error) {
	msg := mlang.T(r.Context(), "Invalid tenant ID")
	if errors.Is(err, mtenant.ErrNotFound) {
		msg = mlang.T(r.Context(), "Missing tenant")
	}
	e := mhttpx.BadRequest(msg)
	e.Err = err
	mhttpx.WriteError(w, r, e)
}
