package mhttpx

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/qq1060656096/drugox/mlang"
)

// ErrUnauthenticated 表示请求带了凭证，但凭证无效（错误、过期、被吊销等）。
var ErrUnauthenticated = errors.New("mhttpx: unauthenticated")

// Account 是鉴权识别出的身份，可以是用户，也可以是调用接口的服务（对应 Drupal 的 AccountInterface）。
// 它只表示"这次请求是谁"，不是业务里的用户实体。
type Account struct {
	// ID 是身份标识，如用户 ID。
	ID string
	// TenantID 是身份所属的租户，可以交给 mtenant.Credential 识别租户。
	TenantID string
	// Claims 是其他身份信息，如角色、权限、令牌声明。
	Claims map[string]any
}

// Authenticator 从请求里识别身份。
type Authenticator interface {
	// Authenticate 返回请求的身份：没带凭证返回 nil, nil；凭证无效返回 ErrUnauthenticated
	// （可以包装）；其他错误（如鉴权服务不可用）原样返回，按 WriteError 的规则响应。
	Authenticate(r *http.Request) (*Account, error)
}

// AuthenticatorFunc 让普通函数实现 Authenticator。
type AuthenticatorFunc func(r *http.Request) (*Account, error)

// Authenticate 调用 f(r)。
func (f AuthenticatorFunc) Authenticate(r *http.Request) (*Account, error) {
	return f(r)
}

// accountKey 是 ctx 里保存身份的 key。
type accountKey struct{}

// Authenticate 返回鉴权中间件：用 a 识别身份，识别出来就放进 ctx（用 AccountFromContext 取）；
// 没带凭证时直接放行，需要登录的路由再用 RequireAuth。
// a 返回 ErrUnauthenticated 时响应 401，并按 RFC 6750 带 WWW-Authenticate: Bearer error="invalid_token"；
// 返回 *Error 时按它的状态码响应，其他错误响应 500。
func Authenticate(a Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, err := a.Authenticate(r)
			if err != nil {
				if _, ok := errors.AsType[*Error](err); !ok && errors.Is(err, ErrUnauthenticated) {
					w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
					err = &Error{
						Status: http.StatusUnauthorized,
						Detail: mlang.T(r.Context(), "Invalid credentials"),
						Err:    err,
					}
				}
				WriteError(w, r, err)
				return
			}
			if p != nil {
				r = r.WithContext(context.WithValue(r.Context(), accountKey{}, p))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAuth 是要求登录的中间件：ctx 里没有身份时响应 401（带 WWW-Authenticate: Bearer），
// 要放在 Authenticate 之后。
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := AccountFromContext(r.Context()); !ok {
			WriteError(w, r, Unauthorized(mlang.T(r.Context(), "Authentication required")))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// AccountFromContext 返回 Authenticate 放进 ctx 的身份，没有时返回 false。
func AccountFromContext(ctx context.Context) (*Account, bool) {
	if ctx == nil {
		return nil, false
	}
	p, ok := ctx.Value(accountKey{}).(*Account)
	return p, ok
}

// BearerAuthenticator 返回从请求头 "Authorization: Bearer <token>" 识别身份的 Authenticator，
// 用 verify 校验令牌。
//
// 没有 Authorization 头或不是 Bearer 方式时返回 nil, nil，可以和其他方式组合；
// Bearer 后面是空的时返回 ErrUnauthenticated。verify 在令牌无效时应返回 ErrUnauthenticated
// （可以包装），返回 nil 身份也按令牌无效处理。verify 为 nil 时 panic。
func BearerAuthenticator(verify func(ctx context.Context, token string) (*Account, error)) Authenticator {
	if verify == nil {
		panic("mhttpx: nil bearer verify func")
	}
	return AuthenticatorFunc(func(r *http.Request) (*Account, error) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			return nil, nil
		}
		token = strings.TrimSpace(token)
		if token == "" {
			return nil, ErrUnauthenticated
		}
		p, err := verify(r.Context(), token)
		if err != nil {
			return nil, err
		}
		if p == nil {
			return nil, ErrUnauthenticated
		}
		return p, nil
	})
}
