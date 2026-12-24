package entry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/oauth/service"
)

// RequireLogin 放进 mhttpx.Account.Claims 的两项，值都是字符串。
const (
	claimLoginName   = "login_name"
	claimAccountCode = "account_code"
)

// RequireLogin 返回要求登录的中间件：请求头要带 Authorization: Bearer <access token>，用 svc 验。
//
// 验过了，当前租户放进 ctx（用 mtenant.ID 取，idb 按它选库），账号也放进 ctx（用 mhttpx.AccountFromContext 取）：
// ID 是账号 ID，TenantID 是租户 ID，Claims 里的 login_name 是登录名、account_code 是账号的编号。
// 租户只从 token 来，请求头、地址里写什么租户都不算。
//
// 之后用这个 ctx 记的日志（错误日志、SQL 日志等）都带上租户，字段名是 mtenant.Key。访问日志在这个中间件外面记，
// 不带租户，要查是哪一家时用 request_id 和里面的日志对上。
//
// 没验过就不往下走，响应是 problem+json：
//
//	没带 token、不是 Bearer      401，WWW-Authenticate: Bearer
//	biz.ErrAccessTokenInvalid    401，WWW-Authenticate: Bearer error="invalid_token"
//	biz.ErrTenantDisabled        403，code 是 TENANT_DISABLED
//	biz.ErrTenantExpired         403，code 是 TENANT_EXPIRED
//	biz.ErrAccountDisabled       403，code 是 ACCOUNT_DISABLED
//	其他错误（如数据库故障）     500，响应里不带内部的错误
func RequireLogin(svc *service.AuthService) func(http.Handler) http.Handler {
	authenticate := mhttpx.Authenticate(mhttpx.BearerAuthenticator(
		func(ctx context.Context, token string) (*mhttpx.Account, error) {
			id, err := svc.Authenticate(ctx, token)
			if err != nil {
				return nil, authError(ctx, err)
			}
			return &mhttpx.Account{
				ID:       strconv.FormatUint(id.AccountID, 10),
				TenantID: strconv.FormatUint(id.TenantID, 10),
				Claims:   map[string]any{claimLoginName: id.LoginName, claimAccountCode: id.AccountCode},
			}, nil
		}))
	return func(next http.Handler) http.Handler {
		return authenticate(mhttpx.RequireAuth(withTenant(next)))
	}
}

// withTenant 是把账号的租户放进 ctx、也加进日志字段的中间件，ctx 里原来带着别的租户时换掉。
// 要放在 mhttpx.RequireAuth 之后：ctx 里一定有账号。
func withTenant(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, _ := mhttpx.AccountFromContext(r.Context())
		ctx := mtenant.WithID(r.Context(), account.TenantID)
		ctx = mlog.WithAttrs(ctx, slog.String(mtenant.Key, account.TenantID))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authError 把鉴权的错误转成 mhttpx.Authenticate 认识的，对应关系见 RequireLogin。
// token 不能认的，响应里不说是哪一种，原因包在错误里，只在 Debug 级别的日志里看得到；表里没有的错误原样返回。
func authError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrAccessTokenInvalid):
		return fmt.Errorf("%w: %w", mhttpx.ErrUnauthenticated, err)
	case errors.Is(err, biz.ErrTenantDisabled):
		return mhttpx.NewError(http.StatusForbidden, codeTenantDisabled, mlang.T(ctx, "Tenant is disabled"))
	case errors.Is(err, biz.ErrTenantExpired):
		return mhttpx.NewError(http.StatusForbidden, codeTenantExpired, mlang.T(ctx, "Tenant has expired"))
	case errors.Is(err, biz.ErrAccountDisabled):
		return mhttpx.NewError(http.StatusForbidden, codeAccountDisabled, mlang.T(ctx, "Account is disabled"))
	}
	return err
}
