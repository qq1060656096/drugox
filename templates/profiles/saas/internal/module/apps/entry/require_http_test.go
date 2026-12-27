package entry

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
)

// TestRequire 检查中间件：能用时往下走，不能用时响应 403 和各自的业务错误码。
func TestRequire(t *testing.T) {
	f := newFixture()
	ctx := tenant(t)
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	tr := translator(t)
	call := func(code string) (int, string, string) {
		t.Helper()
		rec := serve(ctx, tr.Middleware(Require(f.svc, code)(next)), http.MethodGet, "/", "")
		if rec.Code == http.StatusNoContent {
			return rec.Code, "", ""
		}
		p := decode[struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}](t, rec)
		return rec.Code, p.Code, p.Detail
	}
	forbidden := func(app, code, detail string) {
		t.Helper()
		status, gotCode, gotDetail := call(app)
		assert.Equal(t, http.StatusForbidden, status, app)
		assert.Equal(t, code, gotCode, app)
		assert.Equal(t, detail, gotDetail, app)
	}
	allowed := func(app string) {
		t.Helper()
		status, _, _ := call(app)
		assert.Equal(t, http.StatusNoContent, status, app)
	}
	platform := func(_ *service.AppOutput, err error) { require.NoError(t, err) }
	setStatus := func(app string, status int8) {
		t.Helper()
		platform(f.apps.SetAppStatus(iscope.WithMemoryRepositories(t.Context()), &service.SetAppStatusInput{Code: app, Status: status}))
	}

	forbidden("shop", "APP_NOT_INSTALLED", "请先开通应用 shop")
	forbidden("none", "APP_NOT_INSTALLED", "请先开通应用 none")
	for _, code := range []string{"shop", "marketing"} {
		_, err := f.svc.InstallApp(ctx, code)
		require.NoError(t, err)
		allowed(code)
	}

	_, err := f.svc.DisableApp(ctx, &service.DisableAppInput{Code: "shop", Confirmed: true})
	require.NoError(t, err)
	forbidden("shop", "APP_SUBSCRIPTION_DISABLED", "应用 shop 停用着，请先启用")
	forbidden("marketing", "APP_DEPENDENCY_UNAVAILABLE", "应用 marketing 不能用：它依赖的应用 shop 现在不可用")
	_, err = f.svc.EnableApp(ctx, "shop")
	require.NoError(t, err)
	allowed("marketing")

	setStatus("shop", biz.StatusDisabled)
	forbidden("shop", "APP_DISABLED", "应用 shop 已被平台停用")
	setStatus("shop", biz.StatusOnSale)

	_, err = f.svc.GrantApp(ctx, &service.GrantAppInput{TenantCode: "SHOP1", Code: "shop", ExpiresAt: new(at.Add(-time.Second))})
	require.NoError(t, err)
	forbidden("shop", "APP_EXPIRED", "应用 shop 已到期")
}

// TestRequireError 检查查不了时响应 500：仓储出错、没挂鉴权中间件（ctx 里没有租户）。
func TestRequireError(t *testing.T) {
	f := newFixture()
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("must not be called") })
	h := Require(f.svc, "shop")(next)

	rec := serve(iscope.WithMemoryRepositories(t.Context()), h, http.MethodGet, "/", "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	f.repo.FailOn = "list"
	rec = serve(tenant(t), h, http.MethodGet, "/", "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
}
