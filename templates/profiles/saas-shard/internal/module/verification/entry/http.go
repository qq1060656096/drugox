package entry

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/service"
)

// codeTooManyAttempts 是发得太频繁时响应里的业务错误码。
const codeTooManyAttempts = "TOO_MANY_ATTEMPTS"

// HTTP 是本模块的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	POST /public/sms/send-code   发验证码，成功响应 200 和 {}
//
// 不用登录就能调。请求体是 service.SendCodeInput，校验在 biz 里做，错误的转换见 httpError。
type HTTP struct {
	svc *service.CodeService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.CodeService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/public/sms/send-code", mhttpx.Handle(h.sendCode))
}

// sendCode 处理 POST /public/sms/send-code：请求体如 {"mobile": "138 0000 0000", "purpose": 1}。
// 响应是空对象，验证码不在里面。
func (h *HTTP) sendCode(w http.ResponseWriter, r *http.Request) error {
	var in service.SendCodeInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	if err := h.svc.SendCode(r.Context(), &in); err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, struct{}{})
}

// httpError 把 service 返回的错误转成 HTTP 错误：发得太频繁响应 429，业务错误码是 TOO_MANY_ATTEMPTS；
// 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	if errors.Is(err, biz.ErrTooFrequent) {
		return mhttpx.NewError(http.StatusTooManyRequests, codeTooManyAttempts, mlang.T(ctx, "Too many attempts, try again later"))
	}
	return err
}
