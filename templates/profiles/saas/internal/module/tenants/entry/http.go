package entry

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/service"
)

// 响应里的业务错误码。
const (
	codeConflict   = "CONFLICT"              // 手机号注册过，或者自己填的租户编号被占
	codeNoDatabase = "NO_DATABASE_AVAILABLE" // 没有业务库收新租户
)

// HTTP 是本模块的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	POST /public/tenant/register   注册租户，成功响应 200 和 {"tenant_code": "GS000001"}
//
// 不用登录就能调，注册完也不自动登录，响应里没有 token。请求体是 service.RegisterTenantInput，
// 校验在 biz 里做，错误的转换见 httpError。
type HTTP struct {
	svc *service.RegisterService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.RegisterService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/public/tenant/register", mhttpx.Handle(h.registerTenant))
}

// registerTenant 处理 POST /public/tenant/register，请求体如
// {"mobile": "13800000000", "code": "123456", "tenant_name": "Acme", "password": "…"}，还可以带
// name（注册人的姓名，不带时用手机号）、tenant_code、time_zone。
func (h *HTTP) registerTenant(w http.ResponseWriter, r *http.Request) error {
	var in service.RegisterTenantInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	out, err := h.svc.RegisterTenant(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// httpError 把 service 返回的错误转成 HTTP 错误：
//
//   - 手机号注册过、租户编号被占，响应 409，业务错误码是 CONFLICT；
//   - 没有业务库收新租户，响应 503，业务错误码是 NO_DATABASE_AVAILABLE。原来的错误放在 Err 里，
//     mhttpx.WriteError 会把它记成一条错误日志，运维从日志里知道要加业务库；
//   - 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrContactRegistered):
		return mhttpx.NewError(http.StatusConflict, codeConflict, mlang.T(ctx, "This mobile number has already registered a tenant"))
	case errors.Is(err, biz.ErrCodeTaken):
		return mhttpx.NewError(http.StatusConflict, codeConflict, mlang.T(ctx, "The tenant code is already taken"))
	case errors.Is(err, biz.ErrNoDatabase):
		return &mhttpx.Error{
			Status: http.StatusServiceUnavailable,
			Code:   codeNoDatabase,
			Detail: mlang.T(ctx, "Registration is unavailable for now, try again later"),
			Err:    err,
		}
	}
	return err
}
