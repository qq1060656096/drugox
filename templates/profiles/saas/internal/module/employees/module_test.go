package employees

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
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlog"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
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
	dbs    *mdb.Manager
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

	a := &app.App{DB: dbs, Log: logger, Config: source(t, config)}
	f := &fixture{dbs: dbs, router: chi.NewRouter()}
	modules := []app.Module{verification.Module(), account.Module(), tenants.Module(), oauth.Module(), roles.Module(), Module()}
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

// addAdmin 给租户 tenantID 建一个登录名是 name 的管理员员工，和注册时一样：账号、员工、系统角色。一家只能建一个。
func (f *fixture) addAdmin(t *testing.T, tenantID uint64, name string) {
	t.Helper()
	roleUC := rolesbiz.NewRoleUsecase(rolesdata.NewRoleRepo())
	hash, err := iauth.HashPassword(password)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, idb.Public.Transaction(idb.Public.WithDB(t.Context(), f.dbs.MustDefault().DB()), func(ctx context.Context) error {
		created, err := accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()).CreateInternal(ctx, accountbiz.CreateInternalParams{
			TenantID:      tenantID,
			LoginName:     name,
			LoginNameType: accountbiz.LoginNameCustom,
			PasswordHash:  hash,
			Now:           now,
		})
		if err != nil {
			return err
		}
		if _, err := biz.NewEmployeeUsecase(data.NewEmployeeRepo()).CreateForAccount(ctx, biz.CreateForAccountParams{
			TenantID: tenantID, AccountID: created.ID, Name: name, Now: now,
		}); err != nil {
			return err
		}
		roleID, err := roleUC.CreateAdmin(ctx, tenantID, now)
		if err != nil {
			return err
		}
		return roleUC.SetAccountRoles(ctx, tenantID, created.ID, []uint64{roleID}, now)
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

// form 发一个表单请求给 /oauth/token。
func (f *fixture) form(values url.Values) *httptest.ResponseRecorder {
	return f.serve(http.MethodPost, "/oauth/token", "", "application/x-www-form-urlencoded", values.Encode())
}

// passwordForm 是用租户编号和登录名登录的表单。
func passwordForm(tenantCode, name string) url.Values {
	return url.Values{"grant_type": {"password"}, "tenant_code": {tenantCode}, "username": {name}, "password": {password}}
}

// tokens 是登录成功的响应里测试要用的部分。
type tokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// login 用租户编号和登录名登录。
func (f *fixture) login(t *testing.T, tenantCode, name string) tokens {
	t.Helper()
	rec := f.form(passwordForm(tenantCode, name))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := decode[tokens](t, rec)
	require.NotEmpty(t, out.AccessToken)
	return out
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
	Code string `json:"code"`
}

// TestModule 检查模块的声明，以及没配数据库、oauth 段不合格时启动失败。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "employees", m.Name)
	assert.Equal(t, []string{"oauth", "roles"}, m.Requires)

	require.ErrorContains(t, m.Boot(t.Context(), &app.App{}), "employees: database must be configured")
	a := &app.App{DB: new(mdb.Manager), Config: source(t, "oauth:\n  signing_secret: short\n")}
	require.ErrorContains(t, m.Boot(t.Context(), a), "oauth.signing_secret")
}

// TestUpdateEmployeeRollback 检查员工仓储写完后，账号仓储查询失败会让服务回滚整笔修改。
func TestUpdateEmployeeRollback(t *testing.T) {
	f := newFixture(t)
	f.addAdmin(t, 1, "boss")
	token := f.login(t, "SHOP1", "boss").AccessToken

	var updated, failed bool
	require.NoError(t, f.dbs.MustDefault().DB().Callback().Update().After("gorm:update").Register("test:employee_updated", func(tx *gorm.DB) {
		if tx.Statement.Table == "tenant_employee" && tx.RowsAffected == 1 {
			updated = true
		}
	}))
	require.NoError(t, f.dbs.MustDefault().DB().Callback().Query().Before("gorm:query").Register("test:fail_account_lookup", func(tx *gorm.DB) {
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); updated && inTx && tx.Statement.Table == "tenant_account" {
			failed = true
			_ = tx.AddError(assert.AnError)
		}
	}))

	rec := f.call(http.MethodPut, "/tenant/employees/1", token, `{"name":"After"}`)
	require.True(t, failed, "the account lookup should run after the employee update in the transaction: %s", rec.Body.String())
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	var name string
	require.NoError(t, f.dbs.MustDefault().DB().Raw("SELECT name FROM tenant_employee WHERE employee_id = 1").Scan(&name).Error)
	assert.Equal(t, "boss", name)
}

// TestEmployee 从登录走到员工接口：管理员建员工，员工能登录但不能管员工；分了管理员角色能管；停用、启用、删除马上生效。
func TestEmployee(t *testing.T) {
	f := newFixture(t)
	f.addAdmin(t, 1, "boss")
	f.addAdmin(t, 2, "boss")
	admin, other := f.login(t, "SHOP1", "boss").AccessToken, f.login(t, "SHOP2", "boss").AccessToken

	rec := f.call(http.MethodPost, "/tenant/employees", admin,
		`{"login_name":"+86 138-0013-8000","password":"`+password+`","name":"王伟"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	clerk := decode[service.EmployeeOutput](t, rec)
	location := rec.Header().Get("Location")
	assert.Equal(t, "13800138000", clerk.LoginName)
	assert.Equal(t, "00000002", clerk.AccountCode)
	assert.Empty(t, clerk.Roles)

	rec = f.call(http.MethodPost, "/tenant/employees", admin,
		`{"login_name":"13800138000","password":"`+password+`","name":"again"}`)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "LOGIN_NAME_TAKEN", decode[problem](t, rec).Code)

	// 员工用和建号时一样的写法就能登录
	employee := f.login(t, "SHOP1", "138 0013 8000")
	rec = f.call(http.MethodGet, "/tenant/employees", employee.AccessToken, "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Equal(t, "ADMIN_REQUIRED", decode[problem](t, rec).Code)

	// 别家的管理员看不到、动不了这家的员工
	for method, target := range map[string]string{http.MethodGet: location, http.MethodDelete: location} {
		rec = f.call(method, target, other, "")
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s %s: %s", method, target, rec.Body.String())
	}
	rec = f.call(http.MethodPost, location+"/disable", other, "")
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())

	// 停用：原来的 token 进不来，也登录不了；启用后停用前的 access token、refresh token 都不复活
	rec = f.call(http.MethodPost, location+"/disable", admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.call(http.MethodGet, "/tenant/employees", employee.AccessToken, "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	assert.Equal(t, "ACCOUNT_DISABLED", decode[problem](t, rec).Code)
	rec = f.form(passwordForm("SHOP1", "13800138000"))
	assert.Equal(t, "ACCOUNT_DISABLED", decode[problem](t, rec).Code, rec.Body.String())
	rec = f.call(http.MethodPost, location+"/enable", admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.call(http.MethodGet, "/tenant/employees", employee.AccessToken, "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "an access token issued before disabling stays dead: %s", rec.Body.String())
	rec = f.form(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {employee.RefreshToken}})
	assert.Equal(t, "REFRESH_TOKEN_INVALID", decode[problem](t, rec).Code, rec.Body.String())

	// 分了管理员角色就能管员工，但不能动自己
	rec = f.call(http.MethodGet, "/tenant/roles", admin, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	list := decode[struct {
		Items []service.RoleOutput `json:"items"`
	}](t, rec)
	require.Len(t, list.Items, 1)
	body, err := json.Marshal(map[string]any{"role_ids": []uint64{list.Items[0].ID}})
	require.NoError(t, err)
	rec = f.call(http.MethodPut, location+"/roles", admin, string(body))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	roled := decode[service.EmployeeOutput](t, rec)
	require.Len(t, roled.Roles, 1)
	assert.Equal(t, "admin", roled.Roles[0].Code)
	assert.Equal(t, "Administrator", roled.Roles[0].Name)
	employee = f.login(t, "SHOP1", "13800138000")
	rec = f.call(http.MethodGet, "/tenant/employees", employee.AccessToken, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.EqualValues(t, 2, decode[service.ListEmployeeOutput](t, rec).Total)
	rec = f.call(http.MethodPost, location+"/disable", employee.AccessToken, "")
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "CANNOT_CHANGE_SELF", decode[problem](t, rec).Code)

	// 删掉：登录不了，同一个登录名能再建
	rec = f.call(http.MethodDelete, location, admin, "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	rec = f.call(http.MethodGet, location, admin, "")
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	rec = f.form(passwordForm("SHOP1", "13800138000"))
	assert.Equal(t, "INVALID_CREDENTIALS", decode[problem](t, rec).Code, rec.Body.String())
	rec = f.call(http.MethodGet, "/tenant/employees", employee.AccessToken, "")
	assert.NotEqual(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.call(http.MethodPost, "/tenant/employees", admin,
		`{"login_name":"13800138000","password":"`+password+`","name":"again"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	rec = f.call(http.MethodGet, "/tenant/employees", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "the routes require a login")
}
