package entry

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/service"
)

// 失败的响应里 error 的取值：OAuth 2.0 规定的那几个词（RFC 6749 第 5.2 节），不翻译。
const (
	errorInvalidRequest       = "invalid_request"
	errorUnsupportedGrantType = "unsupported_grant_type"
	errorInvalidGrant         = "invalid_grant"
)

// 失败的响应里 code 的取值：本项目自己的业务错误码，不翻译。
const (
	codeValidationFailed    = "VALIDATION_FAILED"
	codeInvalidCredentials  = "INVALID_CREDENTIALS"
	codeAccountDisabled     = "ACCOUNT_DISABLED"
	codeTenantDisabled      = "TENANT_DISABLED"
	codeTenantExpired       = "TENANT_EXPIRED"
	codeRefreshTokenInvalid = "REFRESH_TOKEN_INVALID"
)

// errInvalidForm 表示请求体的表单解析不了、太大，或者里面的值不是合法的文字。
var errInvalidForm = errors.New("oauth: invalid form")

// HTTP 是登录模块的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	POST /oauth/token    用密码登录、用 refresh token 续期，成功响应 200 和 service.TokenOutput
//	POST /oauth/revoke   退出这一次登录，成功响应 200，没有响应体
//
// 都不用登录就能调。它们照 OAuth 2.0 的样子，和别的接口不同：请求体是表单（application/x-www-form-urlencoded），
// 不收 JSON，只认请求体里的值，写在地址问号后面的不算：地址会被写进各处的访问日志，不能放密码和 token；
// 失败的响应不是 problem+json，见 writeError。所有响应都带 Cache-Control: no-store。
type HTTP struct {
	svc *service.TokenService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.TokenService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册登录模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/oauth/token", mhttpx.Handle(h.issueToken))
	r.Post("/oauth/revoke", mhttpx.Handle(h.revoke))
}

// issueToken 处理 POST /oauth/token。
// 登录如 grant_type=password&tenant_code=GS000001&username=13800000000&password=...，
// 续期如 grant_type=refresh_token&refresh_token=...。多带的项不看。
func (h *HTTP) issueToken(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	if err := parseForm(w, r); err != nil {
		return writeError(w, r, err)
	}
	out, err := h.svc.IssueToken(r.Context(), &service.IssueTokenInput{
		GrantType:    r.PostForm.Get("grant_type"),
		TenantCode:   r.PostForm.Get("tenant_code"),
		Username:     r.PostForm.Get("username"),
		Password:     r.PostForm.Get("password"),
		RefreshToken: r.PostForm.Get("refresh_token"),
	})
	if err != nil {
		return writeError(w, r, err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// revoke 处理 POST /oauth/revoke。表单只有一项 token，填这次登录的 refresh token。
func (h *HTTP) revoke(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	if err := parseForm(w, r); err != nil {
		return writeError(w, r, err)
	}
	if err := h.svc.Revoke(r.Context(), &service.RevokeInput{Token: r.PostForm.Get("token")}); err != nil {
		return writeError(w, r, err)
	}
	w.WriteHeader(http.StatusOK)
	return nil
}

// noStore 给响应加上不让缓存的头：响应里有 token，哪一层都不该把它存下来。
// 每个接口一开始就加，这样出错的响应也带着。Pragma 是给只认 HTTP/1.0 的老缓存看的（RFC 6749 第 5.1 节）。
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// parseForm 解析请求体的表单，之后从 r.PostForm 取值，它里面没有地址问号后面的参数。
// 请求体最大 mhttpx.MaxBodyBytes，超过了或者解析不了返回 errInvalidForm；不是表单（如 JSON）时不报错，r.PostForm 是空的。
// 值里有空字符、不是合法的 UTF-8 时也返回它：登录名、租户编号要拿去查库，PostgreSQL 遇到这样的值直接报错。
func parseForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, mhttpx.MaxBodyBytes)
	if err := r.ParseForm(); err != nil {
		return errInvalidForm
	}
	for _, values := range r.PostForm {
		for _, v := range values {
			if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				return errInvalidForm
			}
		}
	}
	return nil
}

// oauthError 是失败的响应体，四项都有。前两项是 OAuth 2.0 规定的，后两项是本项目加的。
type oauthError struct {
	// Error 是 OAuth 2.0 规定的那几个词，如 invalid_grant。
	Error string `json:"error"`
	// ErrorDescription 是给人看的句子，按请求的语言翻译。
	ErrorDescription string `json:"error_description"`
	// Code 是本项目的业务错误码，如 INVALID_CREDENTIALS。
	Code string `json:"code"`
	// RequestID 是这次请求的 ID，和响应头 X-Request-ID 一样。
	RequestID string `json:"request_id"`
}

// writeError 把 service 返回的错误写成 OAuth 形状的失败响应 oauthError，状态码都是 400：
//
//	*mvalid.Error、errInvalidForm    invalid_request         VALIDATION_FAILED
//	biz.ErrUnsupportedGrantType      unsupported_grant_type  VALIDATION_FAILED
//	biz.ErrInvalidCredentials        invalid_grant           INVALID_CREDENTIALS
//	biz.ErrAccountDisabled           invalid_grant           ACCOUNT_DISABLED
//	biz.ErrTenantDisabled            invalid_grant           TENANT_DISABLED
//	biz.ErrTenantExpired             invalid_grant           TENANT_EXPIRED
//	biz.ErrRefreshTokenInvalid       invalid_grant           REFRESH_TOKEN_INVALID
//
// 写好了返回 nil。表里没有的错误（如数据库故障）什么都不写，原样返回，由 mhttpx.Handle 响应 500，
// 那时是 problem+json 的形状，响应里不带内部的错误。
func writeError(w http.ResponseWriter, r *http.Request, err error) error {
	ctx := r.Context()
	body := oauthError{RequestID: mhttpx.RequestIDFromContext(ctx)}
	_, invalid := errors.AsType[*mvalid.Error](err)
	switch {
	case invalid, errors.Is(err, errInvalidForm):
		body.Error, body.Code = errorInvalidRequest, codeValidationFailed
		body.ErrorDescription = mlang.T(ctx, "Missing or invalid parameter")
	case errors.Is(err, biz.ErrUnsupportedGrantType):
		body.Error, body.Code = errorUnsupportedGrantType, codeValidationFailed
		body.ErrorDescription = mlang.T(ctx, "Unsupported grant type")
	case errors.Is(err, biz.ErrInvalidCredentials):
		body.Error, body.Code = errorInvalidGrant, codeInvalidCredentials
		body.ErrorDescription = mlang.T(ctx, "Wrong login name or password")
	case errors.Is(err, biz.ErrAccountDisabled):
		body.Error, body.Code = errorInvalidGrant, codeAccountDisabled
		body.ErrorDescription = mlang.T(ctx, "Account is disabled")
	case errors.Is(err, biz.ErrTenantDisabled):
		body.Error, body.Code = errorInvalidGrant, codeTenantDisabled
		body.ErrorDescription = mlang.T(ctx, "Tenant is disabled")
	case errors.Is(err, biz.ErrTenantExpired):
		body.Error, body.Code = errorInvalidGrant, codeTenantExpired
		body.ErrorDescription = mlang.T(ctx, "Tenant has expired")
	case errors.Is(err, biz.ErrRefreshTokenInvalid):
		body.Error, body.Code = errorInvalidGrant, codeRefreshTokenInvalid
		body.ErrorDescription = mlang.T(ctx, "Login has expired, please sign in again")
	default:
		return err
	}
	return mhttpx.WriteJSON(w, http.StatusBadRequest, body)
}
