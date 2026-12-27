package entry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
)

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)

// fixture 是用内存实现组装的应用模块。应用有：shop、marketing（依赖 shop）、report（收费），都上架了。
// 租户 SHOP1 是 1 号。
type fixture struct {
	repo          *biztest.AppRepo
	subscriptions *biztest.SubscriptionRepo
	apps          *service.AppService
	svc           *service.SubscriptionService
}

// newFixture 创建 fixture，时间停在 at。
func newFixture() *fixture {
	app := func(code, name string, charge int8) biz.App {
		return biz.App{Code: code, Name: name, ChargeType: charge, Status: biz.StatusOnSale}
	}
	f := &fixture{
		repo: biztest.NewAppRepo(
			app("shop", "Shop", biz.ChargeFree),
			app("marketing", "Marketing", biz.ChargeFree),
			app("report", "Report", biz.ChargePaid),
		),
		subscriptions: biztest.NewSubscriptionRepo(),
	}
	f.repo.Depend("marketing", "shop")
	clock := biz.WithClock(func() time.Time { return at })
	f.apps = service.NewAppService(biz.NewAppUsecase(f.repo, clock))
	f.svc = service.NewSubscriptionService(biz.NewSubscriptionUsecase(f.repo, f.subscriptions, biztest.Tenants{"SHOP1": 1}, clock))
	return f
}

// translator 返回和 app 一样加载好翻译的翻译器：先加载 mhttpx、mvalid 的，再加载本模块的
// （测试的当前目录是 entry/）；默认语言是 zh-CN。
func translator(t *testing.T) *mlang.Translator {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))
	return tr
}

// allow 代替 requireAdmin 放行所有请求，给不关心权限的测试用。
func allow(next http.Handler) http.Handler { return next }

// router 返回挂好语言协商中间件和 HTTP 接口的路由，requireAdmin 一律放行。
func (f *fixture) router(t *testing.T) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Use(translator(t).Middleware, iscopetest.MemoryMiddleware)
	NewHTTP(f.svc, allow).Routes(r)
	return r
}

// tenant 返回带着 1 号租户的 ctx，和鉴权中间件放进去的一样。
func tenant(t *testing.T) context.Context {
	return mtenant.WithID(iscope.WithMemoryRepositories(t.Context()), "1")
}

// serve 发送请求，body 不为空时作为 JSON 请求体。
func serve(ctx context.Context, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// decode 把响应体解码成 T。
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

// problem 检查响应是状态码 status、业务错误码 code、说明 detail 的错误。
func problem(t *testing.T, rec *httptest.ResponseRecorder, status int, code, detail string) {
	t.Helper()
	require.Equal(t, status, rec.Code, rec.Body.String())
	p := decode[mhttpx.Problem](t, rec)
	assert.Equal(t, code, p.Code)
	assert.Equal(t, detail, p.Detail)
}

// TestHTTP 按一家租户用应用的过程检查各个接口的状态码、响应和翻译后的错误提示。
func TestHTTP(t *testing.T) {
	f := newFixture()
	h := f.router(t)
	ctx := tenant(t)
	get := func(target string) *httptest.ResponseRecorder { return serve(ctx, h, http.MethodGet, target, "") }
	post := func(target, body string) *httptest.ResponseRecorder {
		return serve(ctx, h, http.MethodPost, target, body)
	}

	rec := get("/tenant/app-store")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Len(t, decode[service.ListStoreAppsOutput](t, rec).Items, 3)
	rec = get("/tenant/app-store/marketing")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Len(t, decode[service.StoreAppOutput](t, rec).DependsOn, 1)
	problem(t, get("/tenant/app-store/none"), http.StatusNotFound, "", "应用不存在")

	problem(t, post("/tenant/app-store/marketing/install", ""), http.StatusConflict, "APP_DEPENDENCY_MISSING", "请先开通这些应用：Shop")
	problem(t, post("/tenant/app-store/report/install", ""), http.StatusConflict, "APP_PAID", "这是收费应用，请联系平台开通")
	problem(t, post("/tenant/app-store/none/install", ""), http.StatusNotFound, "", "应用不存在")
	rec = post("/tenant/app-store/shop/install", "")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.True(t, decode[service.InstalledAppOutput](t, rec).Available)
	problem(t, post("/tenant/app-store/shop/install", ""), http.StatusConflict, "APP_ALREADY_INSTALLED", "这个应用已经开通过了")
	require.Equal(t, http.StatusCreated, post("/tenant/app-store/marketing/install", "").Code)

	rec = get("/tenant/installed-apps")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Len(t, decode[service.ListInstalledAppsOutput](t, rec).Items, 2)

	for _, body := range []string{"", `{}`, `{"confirmed":false}`} {
		problem(t, post("/tenant/installed-apps/shop/disable", body), http.StatusConflict, "APP_HAS_DEPENDENTS",
			"这些启用着的应用依赖它：Marketing。确定要停用时传 confirmed: true")
	}
	rec = post("/tenant/installed-apps/shop/disable", `{"confirmed":`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	rec = post("/tenant/installed-apps/shop/disable", `{"confirmed":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, biz.SubscriptionDisabled, decode[service.InstalledAppOutput](t, rec).Status)
	rec = post("/tenant/installed-apps/shop/enable", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, biz.SubscriptionEnabled, decode[service.InstalledAppOutput](t, rec).Status)

	rec = post("/tenant/installed-apps/marketing/disable", "") // 没有应用依赖它，不用请求体
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	problem(t, post("/tenant/installed-apps/report/enable", ""), http.StatusNotFound, "", "还没开通这个应用")
	problem(t, post("/tenant/installed-apps/report/disable", ""), http.StatusNotFound, "", "还没开通这个应用")
	problem(t, post("/tenant/installed-apps/none/enable", ""), http.StatusNotFound, "", "应用不存在")
}

// TestDisableChunkedBody 检查分块传的请求体（没有 Content-Length）也读得到。
func TestDisableChunkedBody(t *testing.T) {
	f := newFixture()
	h := f.router(t)
	for _, code := range []string{"shop", "marketing"} {
		rec := serve(tenant(t), h, http.MethodPost, "/tenant/app-store/"+code+"/install", "")
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}
	// io.MultiReader 让 httptest 认不出长度
	req := httptest.NewRequestWithContext(tenant(t), http.MethodPost, "/tenant/installed-apps/shop/disable",
		io.MultiReader(strings.NewReader(`{"confirmed":true}`)))
	req.Header.Set("Content-Type", "application/json")
	require.EqualValues(t, -1, req.ContentLength)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// TestHTTPErrors 检查仓储出错、ctx 里没有租户时响应 500，不把原因告诉调用方。
func TestHTTPErrors(t *testing.T) {
	f := newFixture()
	h := f.router(t)
	for _, req := range []struct{ method, target string }{
		{http.MethodGet, "/tenant/app-store"},
		{http.MethodGet, "/tenant/app-store/shop"},
		{http.MethodPost, "/tenant/app-store/shop/install"},
		{http.MethodGet, "/tenant/installed-apps"},
		{http.MethodPost, "/tenant/installed-apps/shop/enable"},
		{http.MethodPost, "/tenant/installed-apps/shop/disable"},
	} {
		rec := serve(t.Context(), h, req.method, req.target, "")
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "%s %s without a tenant", req.method, req.target)
		assert.NotContains(t, rec.Body.String(), "tenant in context")
	}
}

// TestAdminRoutes 检查 requireAdmin 只挂在改开通记录的三个接口上。
func TestAdminRoutes(t *testing.T) {
	f := newFixture()
	r := chi.NewRouter()
	NewHTTP(f.svc, func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	}).Routes(r)

	for _, target := range []string{"/tenant/app-store", "/tenant/app-store/shop", "/tenant/installed-apps"} {
		rec := serve(tenant(t), r, http.MethodGet, target, "")
		assert.Equal(t, http.StatusOK, rec.Code, "GET %s is open to every account", target)
	}
	for _, target := range []string{
		"/tenant/app-store/shop/install",
		"/tenant/installed-apps/shop/enable",
		"/tenant/installed-apps/shop/disable",
	} {
		rec := serve(tenant(t), r, http.MethodPost, target, "")
		assert.Equal(t, http.StatusForbidden, rec.Code, "POST %s is for administrators", target)
	}
}
