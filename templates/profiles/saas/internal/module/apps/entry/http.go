package entry

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
)

// 安装、启用停用的响应里的业务错误码。
const (
	codeAlreadyInstalled  = "APP_ALREADY_INSTALLED"  // 开通过了
	codePaidApp           = "APP_PAID"               // 收费应用只能由平台开通
	codeDependencyMissing = "APP_DEPENDENCY_MISSING" // 它依赖的应用还没开通
	codeHasDependents     = "APP_HAS_DEPENDENTS"     // 有启用着的应用依赖它，要确认
)

// HTTP 是应用模块给租户用的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET  /tenant/app-store                        商店里的应用
//	GET  /tenant/app-store/{code}                 一个应用的详情，带着它依赖的应用
//	POST /tenant/app-store/{code}/install         安装一个免费应用，响应 201
//	GET  /tenant/installed-apps                   开通了的应用，带着能不能用
//	POST /tenant/installed-apps/{code}/enable     启用
//	POST /tenant/installed-apps/{code}/disable    停用；有启用着的应用依赖它时要带请求体 {"confirmed": true}
//
// 路径在 /tenant 下：这些是当前租户管自己账户的接口。租户从请求的 ctx 里取，路径里不带租户 ID，
// 要挂在鉴权中间件后面用。安装、启用、停用只有管理员能调，三个 GET 任何登录账号都能调。
type HTTP struct {
	svc          *service.SubscriptionService
	requireAdmin func(http.Handler) http.Handler
}

// NewHTTP 创建调用 svc 的 HTTP 接口。requireAdmin 是只让管理员通过的中间件（roles.RequireAdmin 返回的那种），
// 只挂在改开通记录的接口上。
func NewHTTP(svc *service.SubscriptionService, requireAdmin func(http.Handler) http.Handler) *HTTP {
	return &HTTP{svc: svc, requireAdmin: requireAdmin}
}

// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/tenant/app-store", mhttpx.Handle(h.listStore))
	r.Get("/tenant/app-store/{code}", mhttpx.Handle(h.getStore))
	r.Get("/tenant/installed-apps", mhttpx.Handle(h.listInstalled))

	admin := r.With(h.requireAdmin) // 改开通记录的接口只给管理员
	admin.Post("/tenant/app-store/{code}/install", mhttpx.Handle(h.install))
	admin.Post("/tenant/installed-apps/{code}/enable", mhttpx.Handle(h.enable))
	admin.Post("/tenant/installed-apps/{code}/disable", mhttpx.Handle(h.disable))
}

// listStore 处理 GET /tenant/app-store。
func (h *HTTP) listStore(w http.ResponseWriter, r *http.Request) error {
	out, err := h.svc.ListStoreApps(r.Context())
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// getStore 处理 GET /tenant/app-store/{code}。
func (h *HTTP) getStore(w http.ResponseWriter, r *http.Request) error {
	out, err := h.svc.GetStoreApp(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// install 处理 POST /tenant/app-store/{code}/install，不读请求体。
func (h *HTTP) install(w http.ResponseWriter, r *http.Request) error {
	out, err := h.svc.InstallApp(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// listInstalled 处理 GET /tenant/installed-apps。
func (h *HTTP) listInstalled(w http.ResponseWriter, r *http.Request) error {
	out, err := h.svc.ListInstalledApps(r.Context())
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// enable 处理 POST /tenant/installed-apps/{code}/enable，不读请求体。
func (h *HTTP) enable(w http.ResponseWriter, r *http.Request) error {
	out, err := h.svc.EnableApp(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// disable 处理 POST /tenant/installed-apps/{code}/disable。请求体可以不带，带了是 {"confirmed": true}。
func (h *HTTP) disable(w http.ResponseWriter, r *http.Request) error {
	var in service.DisableAppInput
	if r.ContentLength != 0 { // 没带请求体时是 0，分块传的是 -1
		if err := mhttpx.ReadJSON(r, &in); err != nil {
			return err // 请求体有问题响应 400
		}
	}
	in.Code = chi.URLParam(r, "code")
	out, err := h.svc.DisableApp(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// httpError 把 service 返回的错误转成 HTTP 错误：
//
//   - 没有这个应用（或者租户看不到）、没开通，响应 404；
//   - 开通过了、收费应用、依赖的应用没开通、有启用着的应用依赖它，响应 409，业务错误码见上面的常量；
//   - 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	if e, ok := errors.AsType[*biz.MissingDependenciesError](err); ok {
		return mhttpx.NewError(http.StatusConflict, codeDependencyMissing,
			mlang.T(ctx, "Install these apps first: {{.Apps}}", map[string]any{"Apps": appNames(e.Apps)}))
	}
	if e, ok := errors.AsType[*biz.DependentsError](err); ok {
		return mhttpx.NewError(http.StatusConflict, codeHasDependents,
			mlang.T(ctx, "These enabled apps depend on it: {{.Apps}}. Send confirmed: true to disable it anyway",
				map[string]any{"Apps": appNames(e.Apps)}))
	}
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "App not found"))
	case errors.Is(err, biz.ErrNotInstalled):
		return mhttpx.NotFound(mlang.T(ctx, "The app is not installed"))
	case errors.Is(err, biz.ErrInstalled):
		return mhttpx.NewError(http.StatusConflict, codeAlreadyInstalled, mlang.T(ctx, "The app is already installed"))
	case errors.Is(err, biz.ErrPaid):
		return mhttpx.NewError(http.StatusConflict, codePaidApp,
			mlang.T(ctx, "This is a paid app, contact the platform to have it opened"))
	}
	return err
}

// appNames 用 ", " 连接应用的名字。
func appNames(apps []*biz.App) string {
	names := make([]string, len(apps))
	for i, a := range apps {
		names[i] = a.Name
	}
	return strings.Join(names, ", ")
}
