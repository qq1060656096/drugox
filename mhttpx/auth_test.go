package mhttpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// invalidToken 是令牌无效时的 WWW-Authenticate 头（RFC 6750）。
const invalidToken = `Bearer error="invalid_token"`

// testAccount 是令牌 good 对应的身份。
var testAccount = &Account{ID: "u1", TenantID: "t1", Claims: map[string]any{"role": "admin"}}

// verifyToken 是测试用的令牌校验函数。
func verifyToken(_ context.Context, token string) (*Account, error) {
	switch token {
	case "good":
		return testAccount, nil
	case "expired":
		return nil, fmt.Errorf("token expired: %w", ErrUnauthenticated)
	case "banned":
		return nil, Forbidden("Account banned")
	case "revoked":
		return nil, Unauthorized("Session revoked")
	case "nil":
		return nil, nil
	case "down":
		return nil, errors.New("session store down")
	}
	return nil, ErrUnauthenticated
}

// authResult 记录一次请求经过鉴权中间件后的结果。
type authResult struct {
	status     int
	detail     string // 错误响应的 detail
	challenge  string // 响应头 WWW-Authenticate
	nextCalled bool
	account    *Account // next 从 ctx 里取到的身份
}

// serveAuth 用 Authenticate(BearerAuthenticator(verifyToken)) 加上 extra 处理请求。
func serveAuth(t *testing.T, ctx context.Context, authorization string, extra ...func(http.Handler) http.Handler) authResult {
	t.Helper()
	captureDefaultLog(t) // 不让 500 的错误日志输出到终端
	var res authResult
	var h http.Handler = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		res.nextCalled = true
		res.account, _ = AccountFromContext(r.Context())
	})
	for _, mw := range extra {
		h = mw(h)
	}
	h = Authenticate(BearerAuthenticator(verifyToken))(h)

	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/me", nil)
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	res.status = rec.Code
	res.challenge = rec.Header().Get("WWW-Authenticate")
	if rec.Code != http.StatusOK {
		res.detail = decodeProblem(t, rec).Detail
	}
	return res
}

func TestAuthenticate(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
		want          authResult
	}{
		{name: "no credentials", want: authResult{status: 200, nextCalled: true}},
		{name: "other scheme", authorization: "Basic dTpw", want: authResult{status: 200, nextCalled: true}},
		{name: "valid", authorization: "Bearer good", want: authResult{status: 200, nextCalled: true, account: testAccount}},
		{name: "scheme case insensitive", authorization: "bearer  good ", want: authResult{status: 200, nextCalled: true, account: testAccount}},
		{name: "empty token", authorization: "Bearer ", want: authResult{status: 401, detail: "Invalid credentials", challenge: invalidToken}},
		{name: "scheme only", authorization: "Bearer", want: authResult{status: 401, detail: "Invalid credentials", challenge: invalidToken}},
		{name: "invalid token", authorization: "Bearer bad", want: authResult{status: 401, detail: "Invalid credentials", challenge: invalidToken}},
		{name: "wrapped unauthenticated", authorization: "Bearer expired", want: authResult{status: 401, detail: "Invalid credentials", challenge: invalidToken}},
		{name: "nil account", authorization: "Bearer nil", want: authResult{status: 401, detail: "Invalid credentials", challenge: invalidToken}},
		{name: "http 401 error", authorization: "Bearer revoked", want: authResult{status: 401, detail: "Session revoked", challenge: "Bearer"}},
		{name: "http error", authorization: "Bearer banned", want: authResult{status: 403, detail: "Account banned"}},
		{name: "internal error", authorization: "Bearer down", want: authResult{status: 500}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, serveAuth(t, t.Context(), tt.authorization))
		})
	}
}

func TestRequireAuth(t *testing.T) {
	tests := []struct {
		name          string
		ctx           context.Context
		authorization string
		want          authResult
	}{
		{name: "anonymous", ctx: t.Context(), want: authResult{status: 401, detail: "Authentication required", challenge: "Bearer"}},
		{name: "anonymous zh-CN", ctx: zhContext(t), want: authResult{status: 401, detail: "需要身份认证", challenge: "Bearer"}},
		{name: "invalid token zh-CN", ctx: zhContext(t), authorization: "Bearer bad", want: authResult{status: 401, detail: "凭证无效", challenge: invalidToken}},
		{name: "authenticated", ctx: t.Context(), authorization: "Bearer good", want: authResult{status: 200, nextCalled: true, account: testAccount}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, serveAuth(t, tt.ctx, tt.authorization, RequireAuth))
		})
	}
}

func TestAuthenticatorFunc(t *testing.T) {
	a := AuthenticatorFunc(func(r *http.Request) (*Account, error) {
		return &Account{ID: r.Header.Get("X-User")}, nil
	})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-User", "u2")
	p, err := a.Authenticate(r)
	require.NoError(t, err)
	assert.Equal(t, &Account{ID: "u2"}, p)
}

func TestAccountFromContextEmpty(t *testing.T) {
	p, ok := AccountFromContext(t.Context())
	assert.False(t, ok)
	assert.Nil(t, p)
	_, ok = AccountFromContext(nil) //nolint:staticcheck // 测试 nil ctx
	assert.False(t, ok)
}

func TestBearerAuthenticatorNilVerify(t *testing.T) {
	assert.PanicsWithValue(t, "mhttpx: nil bearer verify func", func() {
		BearerAuthenticator(nil)
	})
}
