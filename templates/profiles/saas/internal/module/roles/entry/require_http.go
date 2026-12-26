package entry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/service"
)

// codeAdminRequired 是 RequireAdmin 拒绝请求时响应里的业务错误码，状态码是 403。
const codeAdminRequired = "ADMIN_REQUIRED"

// RequireAdmin 返回只让当前租户的管理员通过的中间件，用 svc 查。要放在鉴权中间件后面：租户和账号从请求的 ctx 里取，
// ctx 里没有是程序的错，响应 500。
//
// 账号没分系统角色时不往下走，响应 403，业务错误码是 ADMIN_REQUIRED。每个请求查一次，不缓存，
// 所以摘掉角色以后下一次请求就进不来。
func RequireAdmin(svc *service.RoleService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
			id, err := accountID(r.Context())
			if err != nil {
				return err
			}
			admin, err := svc.IsAdmin(r.Context(), id)
			if err != nil {
				return err
			}
			if !admin {
				return mhttpx.NewError(http.StatusForbidden, codeAdminRequired,
					mlang.T(r.Context(), "Only administrators can do this"))
			}
			next.ServeHTTP(w, r)
			return nil
		})
	}
}

// accountID 返回 ctx 里登录的账号 ID。
func accountID(ctx context.Context) (uint64, error) {
	account, ok := mhttpx.AccountFromContext(ctx)
	if !ok {
		return 0, errors.New("roles: no account in the context, put RequireAdmin after oauth.RequireLogin")
	}
	id, err := strconv.ParseUint(account.ID, 10, 63)
	if err != nil {
		return 0, fmt.Errorf("roles: account id in the context: %w", err)
	}
	return id, nil
}
