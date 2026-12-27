package entry

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	employeesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	employeesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/data"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/service"
	verificationbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz/biztest"
	verificationdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/data"
	verificationservice "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
)

// fixture 是注册租户的 HTTP 接口：临时库、能拨的时钟，验证码发到 sender，错误日志记在 log 里。
type fixture struct {
	router http.Handler
	dbs    *mdb.Manager
	codes  *verificationbiz.CodeUsecase
	sender *biztest.Sender
	clock  *biztest.Clock
	log    *bytes.Buffer
}

// newFixture 组装 fixture，还没有登记业务库。和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的
// （测试的当前目录是 entry/），默认语言是 zh-CN。默认时区是 Asia/Shanghai。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))

	f := &fixture{
		dbs:    idbtest.Open(t),
		sender: new(biztest.Sender),
		clock:  biztest.NewClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)),
		log:    new(bytes.Buffer),
	}
	f.codes = verificationbiz.NewCodeUsecase(verificationdata.NewCodeRepo(), f.sender, verificationbiz.WithClock(f.clock.Now))
	repo := data.NewRegisterRepo(func() ([]string, error) { return idb.Databases(f.dbs) })
	uc := biz.NewRegisterUsecase(repo, "Asia/Shanghai", biz.WithClock(f.clock.Now))
	r := chi.NewRouter()
	r.Use(iscope.Middleware(f.dbs), tr.Middleware, mhttpx.ErrorLog(slog.New(slog.NewJSONHandler(f.log, nil))))
	NewHTTP(service.NewRegisterService(uc, f.codes,
		accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()),
		rolesbiz.NewRoleUsecase(rolesdata.NewRoleRepo()),
		employeesbiz.NewEmployeeUsecase(employeesdata.NewEmployeeRepo()),
	)).Routes(r)
	f.router = r
	return f
}

// post 把 body 发给注册的接口。
func (f *fixture) post(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/public/tenant/register", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// sendCode 给手机号 mobile 发一条注册用的验证码，返回验证码的原文。
func (f *fixture) sendCode(t *testing.T, mobile string) string {
	t.Helper()
	svc := verificationservice.NewCodeService(f.codes)
	require.NoError(t, svc.SendCode(iscope.WithManager(t.Context(), f.dbs), &verificationservice.SendCodeInput{Mobile: mobile, Purpose: int(verificationbiz.PurposeRegister)}))
	return f.sender.LastCode()
}

// requestBody 返回请求体：必填的四项都有，再加上 extra 里的。
func requestBody(t *testing.T, mobile, code string, extra map[string]string) string {
	t.Helper()
	m := map[string]string{"mobile": mobile, "code": code, "tenant_name": "一号店", "password": "passw0rd"}
	for k, v := range extra {
		m[k] = v
	}
	b, err := json.Marshal(m)
	require.NoError(t, err)
	return string(b)
}

// problem 解码出错的响应体。
func problem(t *testing.T, rec *httptest.ResponseRecorder) mhttpx.Problem {
	t.Helper()
	var p mhttpx.Problem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p), rec.Body.String())
	return p
}

// tenantRow 是表 tenant 里注册写进去的几列。
type tenantRow struct {
	TenantID          uint64
	Name              string
	RegistrantContact string
	DBName            string `gorm:"column:db_name"`
	TimeZone          string
}

// tenant 查编号是 code 的租户。
func (f *fixture) tenant(t *testing.T, code string) tenantRow {
	t.Helper()
	var row tenantRow
	require.NoError(t, f.dbs.MustDefault().WithContext(t.Context()).
		Raw("SELECT tenant_id, name, registrant_contact, db_name, time_zone FROM tenant WHERE tenant_code = ?", code).Scan(&row).Error)
	require.NotZero(t, row.TenantID, "tenant %s", code)
	return row
}

// tenantCount 返回有几家租户。
func (f *fixture) tenantCount(t *testing.T) (n int64) {
	t.Helper()
	require.NoError(t, f.dbs.MustDefault().WithContext(t.Context()).Raw("SELECT COUNT(*) FROM tenant").Scan(&n).Error)
	return n
}

// employeeName 返回租户 tenantID 的员工的姓名，这家要只有一个员工。
func (f *fixture) employeeName(t *testing.T, tenantID uint64) (name string) {
	t.Helper()
	require.NoError(t, f.dbs.MustDefault().WithContext(t.Context()).
		Raw("SELECT name FROM tenant_employee WHERE tenant_id = ?", tenantID).Scan(&name).Error)
	return name
}

// TestRegisterTenant 检查注册成功响应 200，只有租户编号；登录要用的都写进了库，没填的姓名用手机号、时区用默认的。
func TestRegisterTenant(t *testing.T) {
	f := newFixture(t)
	database(t, f.dbs, "add", "shop_biz_01", "--accept-new-tenant")
	rec := f.post(requestBody(t, "+86 138-0000-0001", f.sendCode(t, "13800000001"), nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"tenant_code": "GS000001"}`, rec.Body.String())

	row := f.tenant(t, "GS000001")
	assert.Equal(t, tenantRow{
		TenantID: row.TenantID, Name: "一号店", RegistrantContact: "13800000001", DBName: "shop_biz_01", TimeZone: "Asia/Shanghai",
	}, row)
	var account struct{ LoginName, Code, PasswordHash string }
	require.NoError(t, f.dbs.MustDefault().WithContext(t.Context()).
		Raw("SELECT login_name, code, password_hash FROM tenant_account WHERE tenant_id = ?", row.TenantID).Scan(&account).Error)
	assert.Equal(t, "13800000001", account.LoginName)
	assert.Equal(t, "00000001", account.Code)
	assert.True(t, iauth.CheckPassword(account.PasswordHash, "passw0rd"))
	assert.Equal(t, "13800000001", f.employeeName(t, row.TenantID))

	// 自己填姓名、编号和时区
	extra := map[string]string{"name": " 王伟 ", "tenant_code": " acme ", "time_zone": "America/New_York"}
	rec = f.post(requestBody(t, "13800000002", f.sendCode(t, "13800000002"), extra))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"tenant_code": "ACME"}`, rec.Body.String())
	row = f.tenant(t, "ACME")
	assert.Equal(t, "America/New_York", row.TimeZone)
	assert.Equal(t, "王伟", f.employeeName(t, row.TenantID))
	assert.Empty(t, f.log.String())
}

// TestRegisterTenantInvalid 检查内容不对响应 422，errors 里一项一个字段，提示语是中文的；验证码没用掉，改好了还能注册。
func TestRegisterTenantInvalid(t *testing.T) {
	f := newFixture(t)
	database(t, f.dbs, "add", "shop_biz_01", "--accept-new-tenant")
	code := f.sendCode(t, "13800000001")
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	for _, tt := range []struct {
		name string
		body string
		want []mvalid.FieldError
	}{
		{"everything missing", `{}`, []mvalid.FieldError{
			{Field: "code", Rule: "required", Message: "code 不能为空"},
			{Field: "tenant_name", Rule: "required", Message: "tenant_name 不能为空"},
			{Field: "mobile", Rule: "mobile", Message: "手机号格式不对"},
			{Field: "password", Rule: "min", Message: "密码至少要 8 个字符"},
		}},
		{"optional fields", requestBody(t, "13800000001", code, map[string]string{"tenant_code": "gs000009", "time_zone": "Local"}), []mvalid.FieldError{
			{Field: "tenant_code", Rule: "reserved", Message: "租户编号不能是 GS 加数字，这种编号由系统分配"},
			{Field: "time_zone", Rule: "timezone", Message: "时区不认识，要写地区名，如 Asia/Shanghai"},
		}},
		{"blank tenant code and long password", requestBody(t, "13800000001", code, map[string]string{"tenant_code": " ", "password": strings.Repeat("a", 73)}), []mvalid.FieldError{
			{Field: "tenant_code", Rule: "min", Message: "租户编号不能全是空白"},
			{Field: "password", Rule: "max", Message: "密码太长，最多 72 个字节（一个汉字占 3 个字节）"},
		}},
		{"long name", requestBody(t, "13800000001", code, map[string]string{"name": strings.Repeat("王", 65)}), []mvalid.FieldError{
			{Field: "name", Rule: "max", Message: "name 长度不能超过 64 个字符"},
		}},
		{"full-width tenant code", requestBody(t, "13800000001", code, map[string]string{"tenant_code": "ＧＳ００００６５"}), []mvalid.FieldError{
			{Field: "tenant_code", Rule: "format", Message: "租户编号只能用半角的英文字母、数字和横线"},
		}},
		{"wrong code", requestBody(t, "13800000001", wrong, nil), []mvalid.FieldError{
			{Field: "code", Rule: "invalid", Message: "验证码不对或已过期"},
		}},
		{"code of another mobile", requestBody(t, "13800000002", code, nil), []mvalid.FieldError{
			{Field: "code", Rule: "invalid", Message: "验证码不对或已过期"},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.post(tt.body)
			require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
			assert.ElementsMatch(t, tt.want, problem(t, rec).Errors)
			assert.Zero(t, f.tenantCount(t))
		})
	}
	// 错误次数独立保存，注册失败不能把这次尝试回滚。
	var failures int
	require.NoError(t, f.dbs.MustDefault().WithContext(t.Context()).Raw("SELECT fail_count FROM verification_code").Scan(&failures).Error)
	assert.Equal(t, 1, failures)

	rec := f.post(requestBody(t, "13800000001", code, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// TestRegisterTenantConflict 检查号注册过、编号被占（不分大小写）都响应 409 和 CONFLICT；用过的验证码不能再用。
func TestRegisterTenantConflict(t *testing.T) {
	f := newFixture(t)
	database(t, f.dbs, "add", "shop_biz_01", "--accept-new-tenant")
	first := requestBody(t, "13800000001", f.sendCode(t, "13800000001"), map[string]string{"tenant_code": "acme"})
	require.Equal(t, http.StatusOK, f.post(first).Code)

	rec := f.post(first)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, "the verification code is used: %s", rec.Body.String())

	f.clock.Advance(verificationbiz.SendInterval)
	rec = f.post(requestBody(t, "13800000001", f.sendCode(t, "13800000001"), nil))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "CONFLICT", problem(t, rec).Code)
	assert.Equal(t, "这个手机号已经注册过租户", problem(t, rec).Detail)

	code := f.sendCode(t, "13800000002")
	rec = f.post(requestBody(t, "13800000002", code, map[string]string{"tenant_code": "ACME"}))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Equal(t, "CONFLICT", problem(t, rec).Code)
	assert.Equal(t, "这个租户编号已经被占用", problem(t, rec).Detail)
	assert.EqualValues(t, 1, f.tenantCount(t))

	// 换个编号，同一条验证码还能用
	require.Equal(t, http.StatusOK, f.post(requestBody(t, "13800000002", code, map[string]string{"tenant_code": "acme2"})).Code)
}

// TestRegisterTenantNoDatabase 检查没有业务库收新租户时响应 503，记一条错误日志，原因只在日志里；
// 运维开放一个之后，用同一条验证码能注册。
func TestRegisterTenantNoDatabase(t *testing.T) {
	f := newFixture(t)
	database(t, f.dbs, "add", "shop_biz_01") // 登记了，不收新租户
	body := requestBody(t, "13800000001", f.sendCode(t, "13800000001"), nil)
	rec := f.post(body)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	p := problem(t, rec)
	assert.Equal(t, "NO_DATABASE_AVAILABLE", p.Code)
	assert.Equal(t, "暂时不能注册，请稍后再试", p.Detail)
	assert.NotContains(t, rec.Body.String(), "tenants database", "the reason is only in the log")
	assert.Equal(t, 1, strings.Count(f.log.String(), "\n"), f.log.String())
	assert.Contains(t, f.log.String(), `"level":"ERROR"`)
	assert.Contains(t, f.log.String(), biz.ErrNoDatabase.Error())
	assert.NotContains(t, f.log.String(), "13800000001")

	database(t, f.dbs, "open", "shop_biz_01")
	require.Equal(t, http.StatusOK, f.post(body).Code)
}

// TestRegisterTenantBadBody 检查请求体不是 JSON、有不认识的字段时响应 400。
func TestRegisterTenantBadBody(t *testing.T) {
	f := newFixture(t)
	for _, tt := range []struct{ name, body string }{
		{"not json", `mobile=13800000001`},
		{"unknown field", requestBody(t, "13800000001", "123456", map[string]string{"db_name": "shop_biz_02"})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.post(tt.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
}

// TestRegisterTenantStorageError 检查库出错时（这里是表没了）响应 500，响应里不带内部的错误。
func TestRegisterTenantStorageError(t *testing.T) {
	f := newFixture(t)
	body := requestBody(t, "13800000001", f.sendCode(t, "13800000001"), nil)
	require.NoError(t, f.dbs.MustDefault().WithContext(t.Context()).Exec("DROP TABLE business_database").Error)
	rec := f.post(body)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "business_database")
	assert.Contains(t, f.log.String(), "tenants: find databases that accept new tenants")
}
