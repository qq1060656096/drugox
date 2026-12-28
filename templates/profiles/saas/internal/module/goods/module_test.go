package goods

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees"
	employeesservice "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification"
)

// 这里把项目的模块都装起来，用真的登录接口拿 token，测鉴权挂到商品接口上以后的样子。
// 商品接口自己的各种情况在 entry 包的测试里，鉴权的各种情况在 oauth 模块的测试里。

const (
	// mobile 是三家租户里各自那个账号的登录名：不同租户的登录名可以一样。
	mobile = "13800000000"
	// password 是它们的密码。
	password = "correct horse 1"
)

// config 是测试用的配置：只有 oauth 段有必填的项。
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

// fixture 是装好项目全部模块的应用：一个公共库、两个业务库，里面有 1、2、3 号三家租户（见 idbtest.Seed）。
type fixture struct {
	dbs     *mdb.Manager
	router  *chi.Mux
	logFile string // 应用的日志，验证码从这里取
}

// newFixture 建临时库，和 app 一样按注册顺序 Boot 各个模块，再给每个模块一个独立的路由分组。
// 没挂语言协商的中间件，所以响应里的句子是英文原文。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	f := &fixture{dbs: dbs, router: chi.NewRouter(), logFile: filepath.Join(t.TempDir(), "app.log")}
	logger, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{{Driver: "file", Format: "json", Options: map[string]any{"path": f.logFile}}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logger.Close()) })

	a := &app.App{DB: dbs, Log: logger, Config: source(t, config)}
	modules := []app.Module{verification.Module(), account.Module(), tenants.Module(), oauth.Module(), roles.Module(), employees.Module(), apps.Module(), Module()}
	for _, m := range modules {
		if m.Boot != nil {
			require.NoError(t, m.Boot(t.Context(), a), m.Name)
		}
	}
	for _, m := range modules {
		if m.Routes != nil {
			f.router.With(idbtest.Middleware(a.DB)).Group(func(r chi.Router) { m.Routes(r, a) })
		}
	}
	return f
}

// addAccounts 给 1、2、3 号租户各建一个账号，登录名都是 mobile，密码都是 password。
func (f *fixture) addAccounts(t *testing.T) {
	t.Helper()
	hash, err := iauth.HashPassword(password)
	require.NoError(t, err)
	for _, tenantID := range []uint64{1, 2, 3} {
		require.NoError(t, idb.Public.Transaction(idb.Public.WithDB(t.Context(), f.dbs.MustDefault().DB()), func(ctx context.Context) error {
			_, err := accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()).CreateInternal(ctx, accountbiz.CreateInternalParams{
				TenantID:      tenantID,
				LoginName:     mobile,
				LoginNameType: accountbiz.LoginNameMobile,
				PasswordHash:  hash,
				Now:           time.Now(),
			})
			return err
		}))
	}
}

// exec 在公共库上执行一条语句，要正好改到一行。
func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	res := f.dbs.MustDefault().DB().WithContext(t.Context()).Exec(query, args...)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected, "one row is changed")
}

// serve 发送请求：token 不为空时带上 Authorization: Bearer，body 不为空时是 JSON 请求体；
// header 是另外要带的请求头，一个名字跟一个值。
func (f *fixture) serve(method, target, token, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// login 用租户编号、登录名和密码登录，返回 access token。
func (f *fixture) login(t *testing.T, tenantCode, username, password string) string {
	t.Helper()
	form := url.Values{"grant_type": {"password"}, "tenant_code": {tenantCode}, "username": {username}, "password": {password}}
	rec := f.serve(http.MethodPost, "/oauth/token", "", form.Encode(), "Content-Type", "application/x-www-form-urlencoded")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := decode[struct {
		AccessToken string `json:"access_token"`
	}](t, rec)
	require.NotEmpty(t, out.AccessToken)
	return out.AccessToken
}

// names 用 token 列出商品，返回商品名；target、header 同 serve。
func (f *fixture) names(t *testing.T, target, token string, header ...string) []string {
	t.Helper()
	rec := f.serve(http.MethodGet, target, token, "", header...)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := decode[service.ListGoodsOutput](t, rec)
	names := make([]string, 0, len(out.Items))
	for _, item := range out.Items {
		names = append(names, item.Name)
	}
	return names
}

// decode 把响应体解码成 T。
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

// TestModule 检查模块的声明，以及没配数据库、oauth 段不合格时启动失败。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "goods", m.Name)
	assert.Equal(t, []string{"oauth"}, m.Requires)

	require.ErrorContains(t, m.Boot(t.Context(), &app.App{}), "goods: database must be configured")
	a := &app.App{DB: new(mdb.Manager), Config: source(t, "oauth:\n  signing_secret: short\n")}
	require.ErrorContains(t, m.Boot(t.Context(), a), "oauth.signing_secret")
}

// publicRoutes 是不登录就能调的全部接口，别的接口都要登录。加了不用登录的接口时写进来。
var publicRoutes = []string{
	"POST /public/sms/send-code",
	"POST /public/tenant/register",
	"POST /oauth/token",
	"POST /oauth/revoke",
}

// pathParam 匹配路由里的路径参数，如 {id}。
var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// TestRoutesRequireLogin 把项目的接口一个个试一遍：除了 publicRoutes 里的，不带 token、token 不对都是 401，没有漏挂的。
func TestRoutesRequireLogin(t *testing.T) {
	f := newFixture(t)
	var routes []string
	require.NoError(t, chi.Walk(f.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes = append(routes, method+" "+route)
		return nil
	}))
	require.Subset(t, routes, publicRoutes)
	require.Subset(t, routes, []string{"GET /goods", "POST /goods", "GET /goods/{id}", "PUT /goods/{id}", "DELETE /goods/{id}"})
	require.Subset(t, routes, []string{
		"GET /tenant/app-store", "GET /tenant/app-store/{code}", "POST /tenant/app-store/{code}/install",
		"GET /tenant/installed-apps", "POST /tenant/installed-apps/{code}/enable", "POST /tenant/installed-apps/{code}/disable",
	})
	require.Subset(t, routes, []string{
		"GET /tenant/roles", "POST /tenant/roles", "GET /tenant/roles/{id}", "PUT /tenant/roles/{id}", "DELETE /tenant/roles/{id}",
	})
	require.Subset(t, routes, []string{
		"GET /tenant/employees", "POST /tenant/employees", "GET /tenant/employees/{id}", "PUT /tenant/employees/{id}",
		"DELETE /tenant/employees/{id}", "POST /tenant/employees/{id}/disable", "POST /tenant/employees/{id}/enable",
		"PUT /tenant/employees/{id}/roles",
	})

	public := make(map[string]bool, len(publicRoutes))
	for _, route := range publicRoutes {
		public[route] = true
	}
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			target := pathParam.ReplaceAllString(path, "1")
			for _, token := range []string{"", "not-a-token"} {
				rec := f.serve(method, target, token, "")
				if public[route] {
					assert.NotEqual(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
				} else {
					assert.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

// TestTenantFromToken 检查租户只从 token 来：1 号租户的 token 加上写着 3 号的请求头、地址里的参数，
// 看到的、新建的还是 1 号的商品；2 号（同一个业务库）和 3 号（别的业务库）都看不到。
func TestTenantFromToken(t *testing.T) {
	f := newFixture(t)
	f.addAccounts(t)
	tokens := map[int]string{}
	for id := 1; id <= 3; id++ {
		tokens[id] = f.login(t, fmt.Sprintf("SHOP%d", id), mobile, password)
		rec := f.serve(http.MethodPost, "/goods", tokens[id], fmt.Sprintf(`{"name":"Goods of %d","price":150}`, id))
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}

	assert.Equal(t, []string{"Goods of 1"}, f.names(t, "/goods", tokens[1], mtenant.Key, "3"))
	assert.Equal(t, []string{"Goods of 1"}, f.names(t, "/goods?"+mtenant.Key+"=3", tokens[1]))
	rec := f.serve(http.MethodPost, "/goods", tokens[1], `{"name":"More of 1","price":150}`, mtenant.Key, "3")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	location := rec.Header().Get("Location")

	assert.Equal(t, []string{"More of 1", "Goods of 1"}, f.names(t, "/goods", tokens[1]), "newest first")
	assert.Equal(t, []string{"Goods of 2"}, f.names(t, "/goods", tokens[2]))
	assert.Equal(t, []string{"Goods of 3"}, f.names(t, "/goods", tokens[3]))
	rec = f.serve(http.MethodGet, location, tokens[2], "", mtenant.Key, "1")
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

// TestDisabledAtOnce 检查租户、账号停用以后，下一次请求就进不来，不影响别的租户；重新启用以后，原来的 token 又能用。
func TestDisabledAtOnce(t *testing.T) {
	f := newFixture(t)
	f.addAccounts(t)
	shop1, shop2 := f.login(t, "SHOP1", mobile, password), f.login(t, "SHOP2", mobile, password)

	for _, tt := range []struct {
		name, query     string
		disable, enable int8
		code            string
	}{
		{"tenant", "UPDATE tenant SET status = ? WHERE tenant_id = 1", tenantsbiz.StatusDisabled, tenantsbiz.StatusEnabled, "TENANT_DISABLED"},
		{"account", "UPDATE tenant_account SET status = ? WHERE tenant_id = 1", accountbiz.StatusDisabled, accountbiz.StatusEnabled, "ACCOUNT_DISABLED"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Empty(t, f.names(t, "/goods", shop1))

			f.exec(t, tt.query, tt.disable)
			rec := f.serve(http.MethodGet, "/goods", shop1, "")
			require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			assert.Equal(t, tt.code, decode[mhttpx.Problem](t, rec).Code)
			assert.Empty(t, f.names(t, "/goods", shop2), "the other tenant is not affected")

			f.exec(t, tt.query, tt.enable)
			assert.Empty(t, f.names(t, "/goods", shop1))
		})
	}
}

// register 登记一个收新租户的业务库，再用真的接口给手机号 newMobile 发验证码、注册一家租户，密码是 password，
// 返回租户编号。一个 fixture 只能调一次。
func (f *fixture) register(t *testing.T, newMobile string) string {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	f.exec(t, "INSERT INTO business_database (name, accept_new_tenant, created_at, updated_at) VALUES (?, ?, ?, ?)", "shop_biz_01", 1, now, now)

	rec := f.serve(http.MethodPost, "/public/sms/send-code", "", `{"mobile":"`+newMobile+`","purpose":1}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	logged, err := os.ReadFile(f.logFile)
	require.NoError(t, err)
	code := regexp.MustCompile(`"code":"([0-9]{6})"`).FindSubmatch(logged)
	require.NotNil(t, code, string(logged))

	rec = f.serve(http.MethodPost, "/public/tenant/register", "",
		fmt.Sprintf(`{"mobile":"%s","code":"%s","tenant_name":"Acme","password":"%s"}`, newMobile, code[1], password))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return decode[struct {
		TenantCode string `json:"tenant_code"`
	}](t, rec).TenantCode
}

// TestPublicRoutes 检查发验证码、注册、登录、退出不带 token 也能用，注册完登录拿到的 token 能建商品。
func TestPublicRoutes(t *testing.T) {
	const newMobile = "13800000009"
	f := newFixture(t)
	tenantCode := f.register(t, newMobile)

	token := f.login(t, tenantCode, newMobile, password)
	rec := f.serve(http.MethodPost, "/goods", token, `{"name":"Pen","price":150}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, []string{"Pen"}, f.names(t, "/goods", token))

	rec = f.serve(http.MethodPost, "/oauth/revoke", "", "token=not-a-refresh-token", "Content-Type", "application/x-www-form-urlencoded")
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// TestRegisteredAdmin 从注册走到员工接口：注册人登录后就是管理员，有自己的员工资料，能建员工；
// 员工能登录但不能管员工；管理员停用他以后，他的下一次请求就进不来。
func TestRegisteredAdmin(t *testing.T) {
	const newMobile = "13800000009"
	f := newFixture(t)
	tenantCode := f.register(t, newMobile)
	admin := f.login(t, tenantCode, newMobile, password)

	rec := f.serve(http.MethodGet, "/tenant/employees", admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	list := decode[employeesservice.ListEmployeeOutput](t, rec)
	require.Len(t, list.Items, 1)
	self := list.Items[0]
	assert.Equal(t, newMobile, self.LoginName)
	assert.Equal(t, newMobile, self.Name, "the mobile number is the name when none is given")
	assert.Equal(t, newMobile, self.Mobile)
	require.Len(t, self.Roles, 1)
	assert.Equal(t, rolesbiz.CodeAdmin, self.Roles[0].Code)

	rec = f.serve(http.MethodPost, "/tenant/employees", admin, `{"login_name":"wang","password":"`+password+`","name":"王伟"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	created := decode[employeesservice.EmployeeOutput](t, rec)
	staff := f.login(t, tenantCode, "wang", password)
	rec = f.serve(http.MethodGet, "/tenant/employees", staff, "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Equal(t, "ADMIN_REQUIRED", decode[mhttpx.Problem](t, rec).Code)

	rec = f.serve(http.MethodPost, fmt.Sprintf("/tenant/employees/%d/disable", created.ID), admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.serve(http.MethodGet, "/tenant/employees", staff, "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Equal(t, "ACCOUNT_DISABLED", decode[mhttpx.Problem](t, rec).Code)
}
