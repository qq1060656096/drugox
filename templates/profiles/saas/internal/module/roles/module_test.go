package roles

import (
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
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification"
)

// password 是测试里账号的密码。
const password = "correct horse 1"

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

// fixture 是装好本模块和它依赖的模块的应用，里面有 1、2、3 号三家租户（见 idbtest.Seed）。
type fixture struct {
	app    *app.App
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

	f := &fixture{app: &app.App{DB: dbs, Log: logger, Config: source(t, config)}, router: chi.NewRouter()}
	modules := []app.Module{verification.Module(), account.Module(), tenants.Module(), oauth.Module(), Module()}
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

// addAccount 给租户 tenantID 建一个登录名是 name 的账号，admin 为 true 时它是这家的管理员。
// 返回账号 ID。一家只能建一个管理员账号。
func (f *fixture) addAccount(t *testing.T, tenantID uint64, name string, admin bool) (id uint64) {
	t.Helper()
	roleUC := biz.NewRoleUsecase(data.NewRoleRepo())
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
		if err != nil {
			return err
		}
		id = created.ID
		if !admin {
			return nil
		}
		roleID, err := roleUC.CreateAdmin(ctx, tenantID, time.Now())
		if err != nil {
			return err
		}
		return roleUC.SetAccountRoles(ctx, tenantID, id, []uint64{roleID}, time.Now())
	}))
	return id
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

// problem 是错误响应里测试要看的部分。
type problem struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// names 用 token 列出角色，返回角色名。
func (f *fixture) names(t *testing.T, token string) []string {
	t.Helper()
	rec := f.call(http.MethodGet, "/tenant/roles", token, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := decode[struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}](t, rec)
	names := []string{}
	for _, item := range out.Items {
		names = append(names, item.Name)
	}
	return names
}

// TestModule 检查模块的声明，以及没配数据库、oauth 段不合格时启动失败。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "roles", m.Name)
	assert.Equal(t, []string{"oauth"}, m.Requires)

	require.ErrorContains(t, m.Boot(t.Context(), &app.App{}), "roles: database must be configured")
	a := &app.App{DB: new(mdb.Manager), Config: source(t, "oauth:\n  signing_secret: short\n")}
	require.ErrorContains(t, m.Boot(t.Context(), a), "oauth.signing_secret")

	_, err := NewUsecase(&app.App{})
	require.ErrorContains(t, err, "roles: database must be configured")
	_, err = RequireAdmin(&app.App{})
	require.ErrorContains(t, err, "roles: database must be configured")
}

// TestAdminOnly 从登录走到角色接口：管理员能增删改查，别的账号得到 403，别家的管理员看不到这家的角色。
func TestAdminOnly(t *testing.T) {
	f := newFixture(t)
	boss := f.addAccount(t, 1, "boss", true)
	f.addAccount(t, 1, "clerk", false)
	f.addAccount(t, 2, "boss", true)
	admin, clerk, other := f.login(t, "SHOP1", "boss"), f.login(t, "SHOP1", "clerk"), f.login(t, "SHOP2", "boss")

	assert.Equal(t, []string{"Administrator"}, f.names(t, admin))
	rec := f.call(http.MethodPost, "/tenant/roles", admin, `{"code":"Sales","name":"销售"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	location := rec.Header().Get("Location")
	rec = f.call(http.MethodPut, location, admin, `{"code":"sales","name":"销售员"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, []string{"Administrator", "销售员"}, f.names(t, admin))

	assert.Equal(t, []string{"Administrator"}, f.names(t, other), "another tenant sees only its own")
	rec = f.call(http.MethodGet, location, other, "")
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	for method, target := range map[string]string{
		http.MethodGet: "/tenant/roles", http.MethodPost: "/tenant/roles",
		http.MethodPut: location, http.MethodDelete: location,
	} {
		rec = f.call(method, target, clerk, `{"code":"x","name":"X"}`)
		require.Equal(t, http.StatusForbidden, rec.Code, "%s %s: %s", method, target, rec.Body.String())
		assert.Equal(t, "ADMIN_REQUIRED", decode[problem](t, rec).Code, "%s %s", method, target)
	}
	rec = f.call(http.MethodGet, "/tenant/roles", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "the routes require a login")

	rec = f.call(http.MethodDelete, location, admin, "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, []string{"Administrator"}, f.names(t, admin))

	// 摘掉管理员的角色，下一次请求就进不来
	require.NoError(t, idb.Public.Transaction(idb.Public.WithDB(t.Context(), f.app.DB.MustDefault().DB()), func(ctx context.Context) error {
		return biz.NewRoleUsecase(data.NewRoleRepo()).RemoveAccount(ctx, 1, boss)
	}))
	rec = f.call(http.MethodGet, "/tenant/roles", admin, "")
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
}

// TestUsecase 检查给别的模块用的用例连的是应用的公共库。
func TestUsecase(t *testing.T) {
	f := newFixture(t)
	boss := f.addAccount(t, 1, "boss", true)
	uc, err := NewUsecase(f.app)
	require.NoError(t, err)

	idbtest.Public(t, f.app.DB, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		ok, err := uc.IsAdmin(ctx, boss)
		require.NoError(t, err)
		assert.True(t, ok)
		byAccount, err := uc.ListAccountRoles(ctx, []uint64{boss})
		require.NoError(t, err)
		require.Len(t, byAccount[boss], 1)
		assert.Equal(t, "Administrator", byAccount[boss][0].Name)
	})

	requireAdmin, err := RequireAdmin(f.app)
	require.NoError(t, err)
	h := requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusInternalServerError, rec.Code, "without the login middleware there is no account")
}
