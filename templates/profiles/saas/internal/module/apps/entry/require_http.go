package entry

import (
	"context"
	"errors"
	"net/http"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
)

// Require 中间件拒绝请求时响应里的业务错误码，状态码都是 403。
const (
	codeNotInstalled          = "APP_NOT_INSTALLED"          // 没开通
	codeSubscriptionDisabled  = "APP_SUBSCRIPTION_DISABLED"  // 租户自己禁用了
	codeExpired               = "APP_EXPIRED"                // 到期了
	codeAppDisabled           = "APP_DISABLED"               // 平台停用了
	codeDependencyUnavailable = "APP_DEPENDENCY_UNAVAILABLE" // 它依赖的应用不能用
)

// Require 返回要求当前租户能用应用 code 的中间件，用 svc 查。要放在鉴权中间件后面：租户从请求的 ctx 里取，
// ctx 里没有租户是程序的错，响应 500。
//
// 不能用时不往下走，响应 403，业务错误码是 APP_NOT_INSTALLED、APP_SUBSCRIPTION_DISABLED、APP_EXPIRED、
// APP_DISABLED 或 APP_DEPENDENCY_UNAVAILABLE。每个请求查一次，所以停用、到期以后下一次请求就进不来。
func Require(svc *service.SubscriptionService, code string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			if err := svc.CheckApp(r.Context(), code); err != nil {
				return requireError(r.Context(), code, err)
			}
			next.ServeHTTP(w, r)
			return nil
		})
	}
}

// requireError 把检查应用 code 的错误转成 HTTP 错误，表里没有的错误原样返回。
func requireError(ctx context.Context, code string, err error) error {
	forbidden := func(errorCode, detail string) error {
		return mhttpx.NewError(http.StatusForbidden, errorCode, detail)
	}
	data := map[string]any{"Code": code}
	// 要先认 *biz.DependencyError：它包着被依赖应用的原因
	if e, ok := errors.AsType[*biz.DependencyError](err); ok {
		data["Dependency"] = e.App.Code
		return forbidden(codeDependencyUnavailable,
			mlang.T(ctx, "The app {{.Code}} cannot be used because the app {{.Dependency}} it depends on is unavailable", data))
	}
	switch {
	case errors.Is(err, biz.ErrNotInstalled):
		return forbidden(codeNotInstalled, mlang.T(ctx, "Install the app {{.Code}} first", data))
	case errors.Is(err, biz.ErrSubscriptionDisabled):
		return forbidden(codeSubscriptionDisabled, mlang.T(ctx, "The app {{.Code}} is disabled, enable it first", data))
	case errors.Is(err, biz.ErrExpired):
		return forbidden(codeExpired, mlang.T(ctx, "The app {{.Code}} has expired", data))
	case errors.Is(err, biz.ErrAppDisabled):
		return forbidden(codeAppDisabled, mlang.T(ctx, "The app {{.Code}} has been disabled by the platform", data))
	}
	return err
}
