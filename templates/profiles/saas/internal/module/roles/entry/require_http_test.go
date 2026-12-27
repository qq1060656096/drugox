package entry

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/qq1060656096/drugox/mhttpx"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
)

// accountHeader 是测试里指定登录账号的请求头。
const accountHeader = "X-Test-Account"

// loggedIn 给 next 套上和鉴权一样放账号的中间件：账号 ID 取自请求头 accountHeader，没带时 ctx 里没有账号。
func loggedIn(next http.Handler) http.Handler {
	return mhttpx.Authenticate(mhttpx.AuthenticatorFunc(func(r *http.Request) (*mhttpx.Account, error) {
		if id := r.Header.Get(accountHeader); id != "" {
			return &mhttpx.Account{ID: id, TenantID: "1"}, nil
		}
		return nil, nil
	}))(next)
}

// get 让账号 id（空串表示没登录）请求 h。
func get(t *testing.T, h http.Handler, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(iscope.WithMemoryRepositories(t.Context()), http.MethodGet, "/", nil)
	if id != "" {
		req.Header.Set(accountHeader, id)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestRequireAdmin 检查中间件：管理员往下走，别的账号响应 403，摘掉角色后下一次请求就进不来。
func TestRequireAdmin(t *testing.T) {
	svc, repo := newService()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := translator(t).Middleware(loggedIn(RequireAdmin(svc)(next)))
	repo.Assign(5, 1)

	rec := get(t, h, "5")
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())

	// 账号 7 只分着自定义角色，账号 8 一个都没分
	for _, id := range []string{"7", "8"} {
		rec = get(t, h, id)
		assert.Equal(t, http.StatusForbidden, rec.Code, "account %s: %s", id, rec.Body.String())
		assert.Equal(t, problem{Code: "ADMIN_REQUIRED", Detail: "只有管理员能做这个操作"}, decode[problem](t, rec), "account %s", id)
	}

	repo.Assign(5)
	rec = get(t, h, "5")
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

// TestRequireAdminError 检查查不了时响应 500：仓储出错、没挂鉴权中间件（ctx 里没有账号）、账号 ID 不是数字。
func TestRequireAdminError(t *testing.T) {
	svc, repo := newService()
	h := loggedIn(RequireAdmin(svc)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("must not be called") })))

	for name, id := range map[string]string{"no account": "", "bad id": "abc"} {
		rec := get(t, h, id)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "%s: %s", name, rec.Body.String())
	}
	repo.FailOn = "admin"
	rec := get(t, h, "5")
	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
}
