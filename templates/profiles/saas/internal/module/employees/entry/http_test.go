package entry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/service"
)

// accountHeader 是测试里指定登录账号的请求头。
const accountHeader = "X-Test-Account"

// fixture 是挂好语言协商和接口的路由，账号从请求头来。
type fixture struct {
	router http.Handler
	store  *biztest.Store
	boss   biz.Employee // 管理员
	clerk  biz.Employee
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

// newFixture 建用内存仓储的接口，里面有一个管理员和一个店员。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{store: biztest.NewStore()}
	f.boss = f.store.Add(biz.Employee{Name: "Boss", LoginName: "boss"})
	f.store.Assign(f.boss.AccountID, biztest.AdminRole)
	f.clerk = f.store.Add(biz.Employee{Name: "Clerk", LoginName: "clerk"})

	r := chi.NewRouter()
	r.Use(translator(t).Middleware, iscopetest.MemoryMiddleware)
	// 和鉴权一样把账号放进 ctx：账号 ID 取自请求头 accountHeader，没带时 ctx 里没有账号
	r.Use(mhttpx.Authenticate(mhttpx.AuthenticatorFunc(func(r *http.Request) (*mhttpx.Account, error) {
		if id := r.Header.Get(accountHeader); id != "" {
			return &mhttpx.Account{ID: id, TenantID: "1"}, nil
		}
		return nil, nil
	})))
	NewHTTP(service.NewEmployeeService(biz.NewEmployeeUsecase(f.store), f.store, f.store, f.store)).Routes(r)
	f.router = r
	return f
}

// call 让账号 id 发一个请求，id 为 0 时没登录，body 不为空时是 JSON 请求体。
func (f *fixture) call(t *testing.T, method, target string, id uint64, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	if id != 0 {
		req.Header.Set(accountHeader, strconv.FormatUint(id, 10))
		req = req.WithContext(mtenant.WithID(req.Context(), "1"))
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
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

// path 返回员工的地址。
func path(id uint64, suffix ...string) string {
	return "/tenant/employees/" + strconv.FormatUint(id, 10) + strings.Join(suffix, "")
}

// TestCRUD 走一遍接口。
func TestCRUD(t *testing.T) {
	f := newFixture(t)
	boss := f.boss.AccountID

	rec := f.call(t, http.MethodPost, "/tenant/employees", boss,
		`{"login_name":"wang","password":"correct horse 1","name":"王","mobile":"13800138000","email":"","position":"店员"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	created := decode[service.EmployeeOutput](t, rec)
	location := rec.Header().Get("Location")
	assert.Equal(t, path(created.ID), location)
	assert.Equal(t, "wang", created.LoginName)

	rec = f.call(t, http.MethodGet, location, boss, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, created, decode[service.EmployeeOutput](t, rec))

	rec = f.call(t, http.MethodPut, location, boss, `{"name":"王伟"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	updated := decode[service.EmployeeOutput](t, rec)
	assert.Equal(t, created.ID, updated.ID)
	assert.Equal(t, "王伟", updated.Name)
	assert.Empty(t, updated.Mobile)

	rec = f.call(t, http.MethodPost, path(created.ID, "/disable"), boss, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.EqualValues(t, 2, decode[service.EmployeeOutput](t, rec).Status)
	rec = f.call(t, http.MethodPost, path(created.ID, "/enable"), boss, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.EqualValues(t, 1, decode[service.EmployeeOutput](t, rec).Status)

	rec = f.call(t, http.MethodPut, path(created.ID, "/roles"), boss, `{"role_ids":[2]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, decode[service.EmployeeOutput](t, rec).Roles, 1)
	rec = f.call(t, http.MethodPut, path(created.ID, "/roles"), boss, `{"role_ids":[]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Empty(t, decode[service.EmployeeOutput](t, rec).Roles)

	rec = f.call(t, http.MethodGet, "/tenant/employees?page=1&size=2", boss, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	list := decode[service.ListEmployeeOutput](t, rec)
	assert.EqualValues(t, 3, list.Total)
	require.Len(t, list.Items, 2)
	assert.Equal(t, created.ID, list.Items[0].ID)

	rec = f.call(t, http.MethodDelete, location, boss, "")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String())
	rec = f.call(t, http.MethodGet, location, boss, "")
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

// TestProblems 检查各种错误的状态码、业务错误码和翻译。
func TestProblems(t *testing.T) {
	f := newFixture(t)
	boss, clerk := f.boss.AccountID, f.clerk.AccountID

	for _, tt := range []struct {
		name, method, target string
		operator             uint64
		body                 string
		status               int
		code, detail         string
	}{
		{"login name taken", http.MethodPost, "/tenant/employees", boss,
			`{"login_name":"clerk","password":"correct horse 1","name":"x"}`, http.StatusConflict, "LOGIN_NAME_TAKEN", "登录名已经被用了"},
		{"disable yourself", http.MethodPost, path(f.boss.ID, "/disable"), boss, "", http.StatusConflict, "CANNOT_CHANGE_SELF", "不能停用、删除自己的账号或改自己的角色"},
		{"delete yourself", http.MethodDelete, path(f.boss.ID), boss, "", http.StatusConflict, "CANNOT_CHANGE_SELF", "不能停用、删除自己的账号或改自己的角色"},
		{"change your own roles", http.MethodPut, path(f.boss.ID, "/roles"), boss, `{"role_ids":[]}`, http.StatusConflict, "CANNOT_CHANGE_SELF", "不能停用、删除自己的账号或改自己的角色"},
		{"not an admin", http.MethodPost, path(f.boss.ID, "/disable"), clerk, "", http.StatusForbidden, "ADMIN_REQUIRED", "只有管理员能做这个操作"},
		{"no employee", http.MethodGet, path(99), boss, "", http.StatusNotFound, "", "员工不存在"},
		{"no role", http.MethodPut, path(f.clerk.ID, "/roles"), boss, `{"role_ids":[99]}`, http.StatusNotFound, "", "角色不存在"},
		{"bad id", http.MethodGet, "/tenant/employees/0", boss, "", http.StatusBadRequest, "", "ID 不合法"},
		{"bad page", http.MethodGet, "/tenant/employees?page=x", boss, "", http.StatusBadRequest, "", ""},
		{"bad body", http.MethodPost, "/tenant/employees", boss, "{", http.StatusBadRequest, "", ""},
		{"login name is not changed here", http.MethodPut, path(f.clerk.ID), boss, `{"name":"x","login_name":"y"}`, http.StatusBadRequest, "", ""},
		{"invalid", http.MethodPost, "/tenant/employees", boss, `{}`, http.StatusUnprocessableEntity, "", ""},
		{"no role ids", http.MethodPut, path(f.clerk.ID, "/roles"), boss, `{}`, http.StatusUnprocessableEntity, "", ""},
		{"too many role ids", http.MethodPut, path(f.clerk.ID, "/roles"), boss,
			`{"role_ids":[` + strings.Repeat("1,", 100) + `1]}`, http.StatusUnprocessableEntity, "", ""},
		{"no account", http.MethodDelete, path(f.clerk.ID), 0, "", http.StatusInternalServerError, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.call(t, tt.method, tt.target, tt.operator, tt.body)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			got := decode[problem](t, rec)
			if tt.code != "" {
				assert.Equal(t, tt.code, got.Code)
			}
			if tt.detail != "" {
				assert.Equal(t, tt.detail, got.Detail)
			}
		})
	}
}

// TestInvalidMessages 检查本模块自己检查的几项的提示语。
func TestInvalidMessages(t *testing.T) {
	f := newFixture(t)
	rec := f.call(t, http.MethodPost, "/tenant/employees", f.boss.AccountID,
		`{"login_name":"a@@b","password":"1","name":"x","mobile":"1","email":"x"}`)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
	out := decode[struct {
		Errors []mvalid.FieldError `json:"errors"`
	}](t, rec)
	messages := map[string]string{}
	for _, e := range out.Errors {
		messages[e.Field] = e.Message
	}
	assert.Equal(t, map[string]string{
		"login_name": "邮箱格式不对",
		"password":   "密码至少要 8 个字符",
		"mobile":     "手机号格式不对",
		"email":      "邮箱格式不对",
	}, messages)
}

// TestStorageError 检查仓储出错时响应 500，响应里不带内部的错误。
func TestStorageError(t *testing.T) {
	f := newFixture(t)
	f.store.FailOn = "list"
	rec := f.call(t, http.MethodGet, "/tenant/employees", f.boss.AccountID, "")
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), biztest.ErrStorage.Error())
}
