package entry

import (
	"context"
	"encoding/json"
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
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/service"
)

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)

// newService 返回用内存仓储的应用层。开始时的角色：1 系统角色，2 店员，3 销售；账号 7 分着店员。
func newService() (*service.RoleService, *biztest.Repo) {
	repo := biztest.NewRepo(
		biz.Role{Type: biz.TypeSystem, Code: biz.CodeAdmin, CreatedAt: at, UpdatedAt: at},
		biz.Role{Type: biz.TypeCustom, Code: "clerk", Name: "店员", CreatedAt: at, UpdatedAt: at},
		biz.Role{Type: biz.TypeCustom, Code: "sales", Name: "销售", CreatedAt: at, UpdatedAt: at},
	)
	repo.Assign(7, 2)
	uc := biz.NewRoleUsecase(repo, biz.WithClock(func() time.Time { return at }))
	return service.NewRoleService(uc), repo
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

// newTestRouter 返回挂好语言协商中间件和 HTTP 接口的路由。
func newTestRouter(t *testing.T, svc *service.RoleService) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Use(translator(t).Middleware, iscopetest.MemoryMiddleware)
	NewHTTP(svc).Routes(r)
	return r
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

// problem 是错误响应里测试要看的部分。
type problem struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// TestHTTP 检查各个 HTTP 入口的状态码、响应、业务错误码和翻译后的错误提示。
func TestHTTP(t *testing.T) {
	tests := []struct {
		name   string
		method string
		target string
		body   string
		status int
		code   string // 409 时的业务错误码
		detail string // 4xx 时 problem 的 detail（默认语言 zh-CN）
		check  func(t *testing.T, rec *httptest.ResponseRecorder)
	}{
		{name: "list", method: http.MethodGet, target: "/tenant/roles", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.ListRoleOutput](t, rec)
				require.Len(t, out.Items, 3)
				assert.Equal(t, "管理员", out.Items[0].Name, "the system role is named in the language of the request")
				assert.Equal(t, []uint64{1, 2, 3}, []uint64{out.Items[0].ID, out.Items[1].ID, out.Items[2].ID})
			}},
		{name: "get", method: http.MethodGet, target: "/tenant/roles/2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				assert.JSONEq(t, `{"role_id":2,"type":2,"code":"clerk","name":"店员","created_at":"2026-12-26T03:00:00.123456Z","updated_at":"2026-12-26T03:00:00.123456Z"}`,
					rec.Body.String())
			}},
		{name: "get missing", method: http.MethodGet, target: "/tenant/roles/9", status: http.StatusNotFound, detail: "角色不存在"},
		{name: "get bad id", method: http.MethodGet, target: "/tenant/roles/abc", status: http.StatusBadRequest, detail: "ID 不合法"},
		{name: "get id over int64", method: http.MethodGet, target: "/tenant/roles/9223372036854775808", status: http.StatusBadRequest, detail: "ID 不合法"},
		{name: "create", method: http.MethodPost, target: "/tenant/roles", body: `{"code":" Cashier ","name":" 收银 "}`, status: http.StatusCreated,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.RoleOutput](t, rec)
				assert.Equal(t, service.RoleOutput{ID: 4, Type: biz.TypeCustom, Code: "cashier", Name: "收银", CreatedAt: at, UpdatedAt: at}, out)
				assert.Equal(t, "/tenant/roles/4", rec.Header().Get("Location"))
			}},
		{name: "create invalid", method: http.MethodPost, target: "/tenant/roles", body: `{"code":"a.b","name":""}`, status: http.StatusUnprocessableEntity,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				fields := decode[mhttpx.Problem](t, rec).Errors
				require.Len(t, fields, 2, rec.Body.String())
				assert.Equal(t, []string{"name", "required"}, []string{fields[0].Field, fields[0].Rule})
				assert.Equal(t, []string{"code", "format", "角色编码只能是小写字母、数字、下划线和横线"},
					[]string{fields[1].Field, fields[1].Rule, fields[1].Message})
			}},
		{name: "create admin", method: http.MethodPost, target: "/tenant/roles", body: `{"code":"admin","name":"X"}`, status: http.StatusUnprocessableEntity,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				fields := decode[mhttpx.Problem](t, rec).Errors
				require.Len(t, fields, 1, rec.Body.String())
				assert.Equal(t, "角色编码 admin 是系统角色专用的", fields[0].Message)
			}},
		{name: "create taken", method: http.MethodPost, target: "/tenant/roles", body: `{"code":"clerk","name":"X"}`, status: http.StatusConflict,
			code: "ROLE_CODE_TAKEN", detail: "角色编码已经被用了"},
		{name: "create broken body", method: http.MethodPost, target: "/tenant/roles", body: `{`, status: http.StatusBadRequest},
		{name: "update id in body", method: http.MethodPut, target: "/tenant/roles/2", body: `{"code":"x","name":"X","role_id":3}`,
			status: http.StatusBadRequest},
		{name: "update", method: http.MethodPut, target: "/tenant/roles/2", body: `{"code":"cashier","name":"收银"}`, status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.RoleOutput](t, rec)
				assert.Equal(t, []string{"cashier", "收银"}, []string{out.Code, out.Name})
				assert.Equal(t, uint64(2), out.ID)
			}},
		{name: "update missing", method: http.MethodPut, target: "/tenant/roles/9", body: `{"code":"x","name":"X"}`, status: http.StatusNotFound,
			detail: "角色不存在"},
		{name: "update taken", method: http.MethodPut, target: "/tenant/roles/2", body: `{"code":"sales","name":"X"}`, status: http.StatusConflict,
			code: "ROLE_CODE_TAKEN", detail: "角色编码已经被用了"},
		{name: "update system role", method: http.MethodPut, target: "/tenant/roles/1", body: `{"code":"admin","name":"X"}`, status: http.StatusConflict,
			code: "ROLE_NOT_EDITABLE", detail: "只有自定义角色能修改和删除"},
		{name: "delete", method: http.MethodDelete, target: "/tenant/roles/3", status: http.StatusNoContent,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) { assert.Empty(t, rec.Body.String()) }},
		{name: "delete system role", method: http.MethodDelete, target: "/tenant/roles/1", status: http.StatusConflict,
			code: "ROLE_NOT_EDITABLE", detail: "只有自定义角色能修改和删除"},
		{name: "delete assigned", method: http.MethodDelete, target: "/tenant/roles/2", status: http.StatusConflict,
			code: "ROLE_IN_USE", detail: "还有员工分着这个角色，先取消分配"},
		{name: "delete missing", method: http.MethodDelete, target: "/tenant/roles/9", status: http.StatusNotFound, detail: "角色不存在"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := newService()
			rec := serve(t.Context(), newTestRouter(t, svc), tt.method, tt.target, tt.body)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.detail != "" || tt.code != "" {
				p := decode[problem](t, rec)
				assert.Equal(t, tt.detail, p.Detail)
				if tt.code != "" {
					assert.Equal(t, tt.code, p.Code)
				}
			}
			if tt.check != nil {
				tt.check(t, rec)
			}
		})
	}
}

// TestStorageError 检查仓储出错时响应 500，响应里不带内部的错误。
func TestStorageError(t *testing.T) {
	for op, request := range map[string][2]string{
		"list":   {http.MethodGet, "/tenant/roles"},
		"find":   {http.MethodGet, "/tenant/roles/2"},
		"save":   {http.MethodPost, "/tenant/roles"},
		"update": {http.MethodPut, "/tenant/roles/2"},
		"delete": {http.MethodDelete, "/tenant/roles/3"},
	} {
		svc, repo := newService()
		repo.FailOn = op
		body := ""
		if request[0] == http.MethodPost || request[0] == http.MethodPut {
			body = `{"code":"x","name":"X"}`
		}
		rec := serve(t.Context(), newTestRouter(t, svc), request[0], request[1], body)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, "%s: %s", op, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), biztest.ErrStorage.Error(), op)
	}
}
