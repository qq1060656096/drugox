package entry

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accounttxn "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/txn"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/service"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// 鉴权用的是真的时间，这里的 access token 直接用签名器按真的时间签，不走登录接口（fixture 的登录用的是假钟）。

// whoPath 是测试里那个要登录的接口的地址。
const whoPath = "/who"

// who 是测试里那个要登录的接口的响应：中间件放进 ctx 的租户和账号。
type who struct {
	Tenant  string
	Account mhttpx.Account
}

// newProtectedRouter 返回只有一个接口 GET /who 的路由，它挂着 RequireLogin。called 记它被调用了几次。
func newProtectedRouter(t *testing.T, middleware func(http.Handler) http.Handler, uc *biz.AuthUsecase) (router http.Handler, called *int) {
	t.Helper()
	called = new(int)
	r := newMux(t)
	r.With(middleware, RequireLogin(service.NewAuthService(uc))).Get(whoPath, mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		*called++
		tenantID, err := mtenant.ID(r.Context())
		if err != nil {
			return err
		}
		account, ok := mhttpx.AccountFromContext(r.Context())
		if !ok {
			return mhttpx.NotFound("no account in the context")
		}
		return mhttpx.WriteJSON(w, http.StatusOK, who{Tenant: tenantID, Account: *account})
	}))
	return r, called
}

// get 请求 target，authorization 不为空时作为请求头 Authorization。
func get(h http.Handler, target, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return serve(h, req)
}

// accessToken 给租户 tenantID 的账号 a 签一张 access token，凭证版本是新账号的 1，发出时间是 issuedAt。
func (f *fixture) accessToken(tenantID uint64, a *accounttxn.Created, issuedAt time.Time) string {
	token, _ := f.signer.Sign(iauth.Claims{
		AccountID:         a.ID,
		LoginName:         zhangMobile,
		AccountType:       accountbiz.TypeInternal,
		AccountCode:       a.Code,
		TenantID:          tenantID,
		TenantCode:        gsCode,
		CredentialVersion: 1,
		ChainID:           "01JFW8Q0000000000000000000",
	}, issuedAt)
	return token
}

// TestRequireLogin 检查带着有效的 token 能进：租户、账号都放进了 ctx。请求头 x-tenant-id、地址里的参数写别家的租户都不算；
// Bearer 不分大小写。
func TestRequireLogin(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	other := f.addTenant(t, "GS000002")
	router, _ := newProtectedRouter(t, iscope.Middleware(f.dbs), f.auth)
	token := f.accessToken(tenantID, zhang, time.Now())

	want := who{
		Tenant: strconv.FormatUint(tenantID, 10),
		Account: mhttpx.Account{
			ID:       strconv.FormatUint(zhang.ID, 10),
			TenantID: strconv.FormatUint(tenantID, 10),
			Claims:   map[string]any{"login_name": zhangMobile, "account_code": "00000001"},
		},
	}
	otherID := strconv.FormatUint(other, 10)
	for _, scheme := range []string{"Bearer ", "bearer "} {
		req := httptest.NewRequest(http.MethodGet, whoPath+"?"+mtenant.Key+"="+otherID, nil)
		req.Header.Set("Authorization", scheme+token)
		req.Header.Set(mtenant.Key, otherID)
		rec := serve(router, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var got who
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got), rec.Body.String())
		assert.Equal(t, want, got)
	}
}

// TestRequireLoginLogsTenant 检查登录后的日志带着租户：处理请求时记的错误日志、外层记的访问日志都有，
// 是 token 里的那一家，不是请求头写的，每条只带一次。
func TestRequireLoginLogsTenant(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	other := f.addTenant(t, "GS000002")
	file := filepath.Join(t.TempDir(), "app.log")
	logger, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{{Driver: "file", Format: "json", Options: map[string]any{"path": file}}}})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, logger.Close()) })

	r := newMux(t)
	r.With(iscope.Middleware(f.dbs), mhttpx.AccessLog(logger.Channel("http")), mhttpx.ErrorLog(logger.Channel("http")), RequireLogin(service.NewAuthService(f.auth))).
		Get(whoPath, mhttpx.Handle(func(http.ResponseWriter, *http.Request) error { return errors.New("boom") }))
	req := httptest.NewRequest(http.MethodGet, whoPath, nil)
	req.Header.Set("Authorization", "Bearer "+f.accessToken(tenantID, zhang, time.Now()))
	req.Header.Set(mtenant.Key, strconv.FormatUint(other, 10))
	rec := serve(r, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())

	logged, err := os.ReadFile(file)
	require.NoError(t, err)
	var messages []any
	for text := range strings.Lines(string(logged)) {
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &line), text)
		messages = append(messages, line["msg"])
		assert.Equal(t, strconv.FormatUint(tenantID, 10), line[mtenant.Key], text)
		assert.Equal(t, 1, strings.Count(text, `"`+mtenant.Key+`"`), text)
		assert.Equal(t, rec.Header().Get("X-Request-ID"), line["request_id"], text)
	}
	assert.Equal(t, []any{"http request failed", "http request"}, messages)
}

// TestRequireLoginRejected 检查每一种进不来的情况：状态码、业务错误码、翻译后的说明和 WWW-Authenticate，
// 响应是 problem+json，后面的接口没有被调用。
func TestRequireLoginRejected(t *testing.T) {
	const (
		bearer       = "Bearer"
		invalidToken = `Bearer error="invalid_token"`
	)
	// bearerToken 返回带着老张有效的 token 的请求头
	bearerToken := func(_ *testing.T, f *fixture, tenantID uint64, a *accounttxn.Created) string {
		return "Bearer " + f.accessToken(tenantID, a, time.Now())
	}
	// fixed 返回写死的请求头
	fixed := func(authorization string) func(*testing.T, *fixture, uint64, *accounttxn.Created) string {
		return func(*testing.T, *fixture, uint64, *accounttxn.Created) string { return authorization }
	}

	for _, tt := range []struct {
		name          string
		authorization func(t *testing.T, f *fixture, tenantID uint64, a *accounttxn.Created) string
		change        func(t *testing.T, f *fixture, tenantID uint64, a *accounttxn.Created) // 发请求前改库，nil 表示不改
		status        int
		code          string
		detail        string
		challenge     string // 响应头 WWW-Authenticate
	}{
		{name: "no token", authorization: fixed(""),
			status: http.StatusUnauthorized, detail: "需要身份认证", challenge: bearer},
		{name: "not bearer", authorization: fixed("Basic dXNlcjpwYXNz"),
			status: http.StatusUnauthorized, detail: "需要身份认证", challenge: bearer},
		{name: "bearer without a token", authorization: fixed("Bearer "),
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "not a jwt", authorization: fixed("Bearer not-a-token"),
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "signed with another key",
			authorization: func(t *testing.T, f *fixture, tenantID uint64, a *accounttxn.Created) string {
				signer, err := iauth.NewTokenSigner([]byte("another-key-another-key-another-"), accessTTL)
				require.NoError(t, err)
				return "Bearer " + (&fixture{signer: signer}).accessToken(tenantID, a, time.Now())
			},
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "expired",
			authorization: func(_ *testing.T, f *fixture, tenantID uint64, a *accounttxn.Created) string {
				return "Bearer " + f.accessToken(tenantID, a, time.Now().Add(-accessTTL))
			},
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "tenant not found",
			authorization: func(_ *testing.T, f *fixture, tenantID uint64, a *accounttxn.Created) string {
				return "Bearer " + f.accessToken(tenantID+1, a, time.Now())
			},
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "account of another tenant",
			authorization: func(t *testing.T, f *fixture, _ uint64, a *accounttxn.Created) string {
				return "Bearer " + f.accessToken(f.addTenant(t, "GS000002"), a, time.Now())
			},
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "account deleted", authorization: bearerToken,
			change: func(t *testing.T, f *fixture, _ uint64, a *accounttxn.Created) { f.deleteAccount(t, a.ID) },
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
		{name: "tenant disabled", authorization: bearerToken,
			change: func(t *testing.T, f *fixture, tenantID uint64, _ *accounttxn.Created) {
				f.exec(t, "UPDATE tenant SET status = ? WHERE tenant_id = ?", tenantsbiz.StatusDisabled, tenantID)
			},
			status: http.StatusForbidden, code: "TENANT_DISABLED", detail: "租户已停用"},
		{name: "tenant expired", authorization: bearerToken,
			change: func(t *testing.T, f *fixture, tenantID uint64, _ *accounttxn.Created) {
				past := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Minute)
				f.exec(t, "UPDATE tenant SET expires_at = ? WHERE tenant_id = ?", past, tenantID)
			},
			status: http.StatusForbidden, code: "TENANT_EXPIRED", detail: "租户已到期"},
		{name: "account disabled", authorization: bearerToken,
			change: func(t *testing.T, f *fixture, _ uint64, a *accounttxn.Created) {
				f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", accountbiz.StatusDisabled, a.ID)
			},
			status: http.StatusForbidden, code: "ACCOUNT_DISABLED", detail: "账号已停用"},
		{name: "password changed", authorization: bearerToken,
			change: func(t *testing.T, f *fixture, _ uint64, a *accounttxn.Created) {
				f.exec(t, "UPDATE tenant_account SET credential_version = 2 WHERE account_id = ?", a.ID)
			},
			status: http.StatusUnauthorized, detail: "凭证无效", challenge: invalidToken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			tenantID := f.addTenant(t, gsCode)
			zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
			router, called := newProtectedRouter(t, iscope.Middleware(f.dbs), f.auth)
			authorization := tt.authorization(t, f, tenantID, zhang)
			if tt.change != nil {
				tt.change(t, f, tenantID, zhang)
			}

			rec := get(router, whoPath, authorization)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.Equal(t, tt.challenge, rec.Header().Get("WWW-Authenticate"))
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			var problem mhttpx.Problem
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem), rec.Body.String())
			assert.Equal(t, tt.status, problem.Status)
			assert.Equal(t, tt.code, problem.Code)
			assert.Equal(t, tt.detail, problem.Detail)
			assert.Equal(t, whoPath, problem.Instance)
			assert.NotEmpty(t, problem.RequestID)
			assert.NotContains(t, rec.Body.String(), "oauth:", "the internal reason is not in the response")
			assert.Zero(t, *called, "the handler is not called")
		})
	}
}

// TestRequireLoginInternalError 检查鉴权时库出错：500，不是 401，响应里不带内部的错。不连库。
func TestRequireLoginInternalError(t *testing.T) {
	signer, err := iauth.NewTokenSigner(testSecret, accessTTL)
	require.NoError(t, err)
	router, called := newProtectedRouter(t, iscopetest.MemoryMiddleware, biz.NewAuthUsecase(nil, brokenTenants{}, signer))
	token := (&fixture{signer: signer}).accessToken(1, &accounttxn.Created{ID: 1, Code: "00000001"}, time.Now())

	rec := get(router, whoPath, "Bearer "+token)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	assert.NotContains(t, rec.Body.String(), errBroken.Error())
	assert.Zero(t, *called)
}
