package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mlog"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification"
)

// config 是测试用的配置：本模块没有配置段，oauth 的中间件要签名密钥。
const config = `oauth:
  signing_secret: "0123456789abcdef0123456789abcdef"
  access_ttl: 1h
  refresh_ttl: 720h
`

// source 把 content 写成配置文件再读成配置源。
func source(t *testing.T, content string) *mconfig.Source {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
	src, err := mconfig.Load(file)
	require.NoError(t, err)
	return src
}

// TestModule 检查模块的声明，以及 Boot 之后命令、接口用的都是应用的公共库：命令按编号找得到租户，
// RequireApp 的中间件看得到命令开通的应用。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "apps", m.Name)
	assert.Equal(t, []string{"tenants", "oauth", "roles"}, m.Requires)
	require.ErrorContains(t, m.Boot(t.Context(), &app.App{}), "apps: database must be configured")

	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	require.ErrorContains(t, m.Boot(t.Context(), &app.App{DB: dbs, Config: source(t, "oauth:\n  signing_secret: short\n")}),
		"oauth.signing_secret")
	a := &app.App{DB: dbs, Config: source(t, config)}
	require.NoError(t, m.Boot(t.Context(), a))

	for _, args := range [][]string{
		{"create", "shop", "--name", "Shop"},
		{"publish", "shop"},
		{"grant", "SHOP3", "shop"},
	} {
		cmds := m.Commands(t.Context(), a)
		require.Len(t, cmds, 1)
		assert.Equal(t, "apps", cmds[0].Name())
		var out bytes.Buffer
		cmds[0].SetOut(&out)
		cmds[0].SetArgs(args)
		require.NoError(t, cmds[0].ExecuteContext(idb.Public.WithDB(t.Context(), a.DB.MustDefault().DB())), args)
		assert.Contains(t, out.String(), `"code": "shop"`)
	}

	r := chi.NewRouter()
	r.Use(idbtest.Middleware(a.DB))
	m.Routes(r, a)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tenant/app-store", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "the routes require a login")

	requireShop, err := RequireApp(a, "shop")
	require.NoError(t, err)
	h := requireShop(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for id, want := range map[uint64]int{3: http.StatusNoContent, 1: http.StatusForbidden} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(idb.Public.WithDB(idbtest.Context(t, id), a.DB.MustDefault().DB()), http.MethodGet, "/", nil))
		assert.Equal(t, want, rec.Code, "tenant %d", id)
	}

	_, err = RequireApp(&app.App{}, "shop")
	require.ErrorContains(t, err, "apps: database must be configured")
}

// password 是测试里账号的密码。
const password = "correct horse 1"

// fixture 是装好本模块和它依赖的模块的应用，里面有 1、2、3 号三家租户（见 idbtest.Seed）。
type fixture struct {
	app    *app.App
	apps   app.Module
	router *chi.Mux
}

// newFixture 建临时库，按注册顺序 Boot 各个模块，再给每个模块一个独立的路由分组。
// 没挂语言协商的中间件，所以响应里的句子是英文原文。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	logger, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{
		{Driver: "file", Format: "json", Options: map[string]any{"path": filepath.Join(t.TempDir(), "app.log")}},
	}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logger.Close()) })

	f := &fixture{
		app:    &app.App{DB: dbs, Log: logger, Config: source(t, config)},
		apps:   Module(),
		router: chi.NewRouter(),
	}
	modules := []app.Module{verification.Module(), account.Module(), tenants.Module(), oauth.Module(), roles.Module(), f.apps}
	for _, m := range modules {
		if m.Boot != nil {
			require.NoError(t, m.Boot(t.Context(), f.app), m.Name)
		}
	}
	for _, m := range modules {
		if m.Routes != nil {
			f.router.With(idbtest.Middleware(f.app.DB)).Group(func(r chi.Router) { m.Routes(r, f.app) })
		}
	}
	return f
}

// command 执行平台用的命令 apps。
func (f *fixture) command(t *testing.T, args ...string) {
	t.Helper()
	cmds := f.apps.Commands(t.Context(), f.app)
	require.Len(t, cmds, 1)
	cmds[0].SetOut(new(bytes.Buffer))
	cmds[0].SetArgs(args)
	require.NoError(t, cmds[0].ExecuteContext(idb.Public.WithDB(t.Context(), f.app.DB.MustDefault().DB())), args)
}

// addAccount 给租户 tenantID 建一个登录名是 name 的账号，admin 为 true 时它是这家的管理员。
// 一家只能建一个管理员账号。
func (f *fixture) addAccount(t *testing.T, tenantID uint64, name string, admin bool) {
	t.Helper()
	roleUC := rolesbiz.NewRoleUsecase(rolesdata.NewRoleRepo())
	hash, err := iauth.HashPassword(password)
	require.NoError(t, err)
	require.NoError(t, idb.Public.Transaction(idb.Public.WithDB(t.Context(), f.app.DB.MustDefault().DB()), func(ctx context.Context) error {
		created, err := accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()).CreateInternal(ctx, accountbiz.CreateInternalParams{
			TenantID:      tenantID,
			LoginName:     name,
			LoginNameType: accountbiz.LoginNameCustom,
			PasswordHash:  hash,
			Now:           time.Now(),
		})
		if err != nil || !admin {
			return err
		}
		roleID, err := roleUC.CreateAdmin(ctx, tenantID, time.Now())
		if err != nil {
			return err
		}
		return roleUC.SetAccountRoles(ctx, tenantID, created.ID, []uint64{roleID}, time.Now())
	}))
}

// serve 发送请求：token 不为空时带上 Authorization: Bearer，body 不为空时是请求体，contentType 是它的类型。
func (f *fixture) serve(method, target, token, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// call 带着 token 发一个请求，body 不为空时是 JSON。
func (f *fixture) call(method, target, token, body string) *httptest.ResponseRecorder {
	return f.serve(method, target, token, "application/json", body)
}

// login 用租户编号和登录名登录，返回 access token。
func (f *fixture) login(t *testing.T, tenantCode, name string) string {
	t.Helper()
	form := url.Values{"grant_type": {"password"}, "tenant_code": {tenantCode}, "username": {name}, "password": {password}}
	rec := f.serve(http.MethodPost, "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := decode[struct {
		AccessToken string `json:"access_token"`
	}](t, rec)
	require.NotEmpty(t, out.AccessToken)
	return out.AccessToken
}

// decode 把响应体解码成 T。
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

// TestAdminOnly 从登录走到应用接口：安装、启用、停用只有管理员能调，别的账号得到 403、什么都没改；
// 看商店和开通记录任何登录账号都行。
func TestAdminOnly(t *testing.T) {
	f := newFixture(t)
	f.command(t, "create", "shop", "--name", "Shop")
	f.command(t, "publish", "shop")
	f.addAccount(t, 1, "boss", true)
	f.addAccount(t, 1, "clerk", false)
	admin, clerk := f.login(t, "SHOP1", "boss"), f.login(t, "SHOP1", "clerk")

	const (
		install = "/tenant/app-store/shop/install"
		enable  = "/tenant/installed-apps/shop/enable"
		disable = "/tenant/installed-apps/shop/disable"
	)
	forbidden := func(target string) {
		rec := f.call(http.MethodPost, target, clerk, "")
		require.Equal(t, http.StatusForbidden, rec.Code, "%s: %s", target, rec.Body.String())
		assert.Equal(t, "ADMIN_REQUIRED", decode[struct {
			Code string `json:"code"`
		}](t, rec).Code, target)
	}
	// installed 用 clerk 的 token 看开通记录，返回各条的状态
	installed := func() []int8 {
		rec := f.call(http.MethodGet, "/tenant/installed-apps", clerk, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		out := decode[struct {
			Items []struct {
				Status int8 `json:"status"`
			} `json:"items"`
		}](t, rec)
		statuses := []int8{}
		for _, item := range out.Items {
			statuses = append(statuses, item.Status)
		}
		return statuses
	}

	for _, target := range []string{"/tenant/app-store", "/tenant/app-store/shop"} {
		rec := f.call(http.MethodGet, target, clerk, "")
		require.Equal(t, http.StatusOK, rec.Code, "%s: %s", target, rec.Body.String())
	}
	forbidden(install)
	assert.Empty(t, installed(), "a forbidden install opens nothing")

	rec := f.call(http.MethodPost, install, admin, "")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	forbidden(disable)
	assert.Equal(t, []int8{biz.SubscriptionEnabled}, installed(), "a forbidden disable changes nothing")

	rec = f.call(http.MethodPost, disable, admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	forbidden(enable)
	assert.Equal(t, []int8{biz.SubscriptionDisabled}, installed(), "a forbidden enable changes nothing")

	rec = f.call(http.MethodPost, enable, admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, []int8{biz.SubscriptionEnabled}, installed())
}
