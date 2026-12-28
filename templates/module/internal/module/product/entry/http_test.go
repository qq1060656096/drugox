//drugox:file http

package entry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/module/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz/biztest"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/service"
)

// newTestRouter 用 repo 组装 usecase、service 和 HTTP 接口，返回挂好语言协商中间件的路由。
// 和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的翻译（测试的当前目录是 entry/）；默认语言是 zh-CN。
func newTestRouter(t *testing.T, repo biz.ProductRepo) http.Handler {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))
	r := chi.NewRouter()
	r.Use(tr.Middleware, idbtest.MemoryMiddleware(t))
	NewHTTP(service.NewProductService(biz.NewProductUsecase(repo))).Routes(r)
	return r
}

// serve 发送请求，body 不为空时作为 JSON 请求体。
func serve(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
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

// TestHTTP 检查各个 HTTP 入口的状态码、响应和翻译后的错误提示。
func TestHTTP(t *testing.T) {
	tests := []struct {
		name   string
		method string
		target string
		body   string
		status int
		detail string // 4xx 时 problem 的 detail（默认语言 zh-CN）
		check  func(t *testing.T, rec *httptest.ResponseRecorder)
	}{
		{name: "list", method: http.MethodGet, target: "/products?size=2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.ListProductOutput](t, rec)
				assert.Equal(t, int64(3), out.Total)
				require.Len(t, out.Items, 2)
				assert.Equal(t, uint64(3), out.Items[0].ID, "newest first")
			}},
		{name: "list bad page", method: http.MethodGet, target: "/products?page=x", status: http.StatusBadRequest,
			detail: "查询参数 page 必须是整数"},
		{name: "list invalid size", method: http.MethodGet, target: "/products?size=500", status: http.StatusUnprocessableEntity},
		{name: "list page too large", method: http.MethodGet, target: "/products?page=461168601842738793&size=20", status: http.StatusUnprocessableEntity},
		{name: "get", method: http.MethodGet, target: "/products/2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				assert.Equal(t, "Second", decode[service.ProductOutput](t, rec).Name)
			}},
		{name: "get missing", method: http.MethodGet, target: "/products/9", status: http.StatusNotFound, detail: "记录不存在"},
		{name: "get bad id", method: http.MethodGet, target: "/products/abc", status: http.StatusBadRequest, detail: "ID 不合法"},
		{name: "get id over int64", method: http.MethodGet, target: "/products/9223372036854775808", status: http.StatusBadRequest, detail: "ID 不合法"},
		{name: "create", method: http.MethodPost, target: "/products", body: `{"name":"Pen"}`, status: http.StatusCreated,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.ProductOutput](t, rec)
				assert.Equal(t, uint64(4), out.ID)
				assert.Equal(t, biz.StatusActive, out.Status)
				assert.Equal(t, "/products/4", rec.Header().Get("Location"))
			}},
		{name: "create invalid", method: http.MethodPost, target: "/products", body: `{"name":""}`, status: http.StatusUnprocessableEntity,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				assert.Contains(t, rec.Body.String(), `"name"`)
			}},
		{name: "create unknown field", method: http.MethodPost, target: "/products", body: `{"title":"x"}`, status: http.StatusBadRequest},
		{name: "update", method: http.MethodPut, target: "/products/1", body: `{"name":"Renamed","status":"inactive"}`, status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.ProductOutput](t, rec)
				assert.Equal(t, "Renamed", out.Name)
				assert.Equal(t, biz.StatusInactive, out.Status)
			}},
		{name: "update missing", method: http.MethodPut, target: "/products/9", body: `{"name":"x"}`, status: http.StatusNotFound, detail: "记录不存在"},
		{name: "delete", method: http.MethodDelete, target: "/products/1", status: http.StatusNoContent},
		{name: "delete missing", method: http.MethodDelete, target: "/products/9", status: http.StatusNotFound, detail: "记录不存在"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(newTestRouter(t, biztest.NewRepo(seed...)), tt.method, tt.target, tt.body)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.detail != "" {
				assert.Equal(t, tt.detail, decode[mhttpx.Problem](t, rec).Detail)
			}
			if tt.check != nil {
				tt.check(t, rec)
			}
		})
	}
}

// TestHTTPStorageError 检查数据库故障响应 500，不把内部错误写给调用方。
func TestHTTPStorageError(t *testing.T) {
	repo := biztest.NewRepo(seed...)
	repo.FailOn = "find"
	rec := serve(newTestRouter(t, repo), http.MethodGet, "/products/1", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), biztest.ErrStorage.Error())
}
