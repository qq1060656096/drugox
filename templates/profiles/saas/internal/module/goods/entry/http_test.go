package entry

import (
	"context"
	"encoding/json"
	"fmt"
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

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/service"
)

// seed 是用内存仓储的用例开始时已有的商品：ID 1、2、3。
var seed = []biz.Goods{{Name: "First"}, {Name: "Second"}, {Name: "Third"}}

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 24, 3, 0, 0, 123456000, time.UTC)

// newTestRouter 用 repo 组装 usecase、service 和 HTTP 接口，返回挂好语言协商中间件的路由；时间停在 at。
// 和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的翻译（测试的当前目录是 entry/）；默认语言是 zh-CN。
func newTestRouter(t *testing.T, middleware func(http.Handler) http.Handler, repo biz.GoodsRepo) http.Handler {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))
	r := chi.NewRouter()
	r.Use(tr.Middleware, middleware)
	uc := biz.NewGoodsUsecase(repo, biz.WithClock(func() time.Time { return at }))
	NewHTTP(service.NewGoodsService(uc)).Routes(r)
	return r
}

// serve 发送请求，body 不为空时作为 JSON 请求体。ctx 里带着租户，和鉴权中间件放进去的一样；用内存仓储时不需要。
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

// priceRequired 检查响应里只有一个错误：没有传单价。
func priceRequired(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	fields := decode[mhttpx.Problem](t, rec).Errors
	require.Len(t, fields, 1, rec.Body.String())
	assert.Equal(t, []string{"price", "required"}, []string{fields[0].Field, fields[0].Rule})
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
		{name: "list", method: http.MethodGet, target: "/goods?size=2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.ListGoodsOutput](t, rec)
				assert.Equal(t, int64(3), out.Total)
				assert.Equal(t, []int{1, 2}, []int{out.Page, out.Size})
				require.Len(t, out.Items, 2)
				assert.Equal(t, uint64(3), out.Items[0].ID, "newest first")
			}},
		{name: "list empty page", method: http.MethodGet, target: "/goods?page=9", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				assert.JSONEq(t, `{"items":[],"total":3,"page":9,"size":20}`, rec.Body.String())
			}},
		{name: "list bad page", method: http.MethodGet, target: "/goods?page=x", status: http.StatusBadRequest,
			detail: "查询参数 page 必须是整数"},
		{name: "list invalid size", method: http.MethodGet, target: "/goods?size=500", status: http.StatusUnprocessableEntity},
		{name: "list page too large", method: http.MethodGet, target: "/goods?page=461168601842738793&size=20", status: http.StatusUnprocessableEntity},
		{name: "get", method: http.MethodGet, target: "/goods/2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				assert.Equal(t, "Second", decode[service.GoodsOutput](t, rec).Name)
			}},
		{name: "get missing", method: http.MethodGet, target: "/goods/9", status: http.StatusNotFound, detail: "商品不存在"},
		{name: "get bad id", method: http.MethodGet, target: "/goods/abc", status: http.StatusBadRequest, detail: "ID 不合法"},
		{name: "get id over int64", method: http.MethodGet, target: "/goods/9223372036854775808", status: http.StatusBadRequest, detail: "ID 不合法"},
		{name: "create", method: http.MethodPost, target: "/goods", body: `{"name":" Pen ","price":150}`, status: http.StatusCreated,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				assert.JSONEq(t, `{"goods_id":4,"name":"Pen","price":150,"status":1,"created_at":"2026-12-24T03:00:00.123456Z","updated_at":"2026-12-24T03:00:00.123456Z"}`,
					rec.Body.String())
				assert.Equal(t, "/goods/4", rec.Header().Get("Location"))
			}},
		{name: "create invalid", method: http.MethodPost, target: "/goods", body: `{"name":"","price":-1,"status":3}`, status: http.StatusUnprocessableEntity,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				for _, field := range []string{`"name"`, `"price"`, `"status"`} {
					assert.Contains(t, rec.Body.String(), field)
				}
			}},
		{name: "create free", method: http.MethodPost, target: "/goods", body: `{"name":"Sample","price":0}`, status: http.StatusCreated},
		{name: "create without a price", method: http.MethodPost, target: "/goods", body: `{"name":"Pen"}`, status: http.StatusUnprocessableEntity,
			check: priceRequired},
		{name: "create price null", method: http.MethodPost, target: "/goods", body: `{"name":"Pen","price":null}`, status: http.StatusUnprocessableEntity,
			check: priceRequired},
		{name: "create price not an integer", method: http.MethodPost, target: "/goods", body: `{"name":"Pen","price":1.5}`, status: http.StatusBadRequest},
		{name: "create with a tenant", method: http.MethodPost, target: "/goods", body: `{"name":"Pen","price":150,"tenant_id":3}`, status: http.StatusBadRequest},
		{name: "update", method: http.MethodPut, target: "/goods/1", body: `{"name":"Renamed","price":80,"status":2}`, status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				out := decode[service.GoodsOutput](t, rec)
				assert.Equal(t, "Renamed", out.Name)
				assert.EqualValues(t, 80, out.Price)
				assert.Equal(t, biz.StatusOffSale, out.Status)
			}},
		{name: "update without a price", method: http.MethodPut, target: "/goods/1", body: `{"name":"Renamed"}`, status: http.StatusUnprocessableEntity,
			check: priceRequired},
		{name: "update missing", method: http.MethodPut, target: "/goods/9", body: `{"name":"x","price":80}`, status: http.StatusNotFound, detail: "商品不存在"},
		{name: "delete", method: http.MethodDelete, target: "/goods/1", status: http.StatusNoContent},
		{name: "delete missing", method: http.MethodDelete, target: "/goods/9", status: http.StatusNotFound, detail: "商品不存在"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t.Context(), newTestRouter(t, idbtest.MemoryBusinessMiddleware(t), biztest.NewRepo(seed...)), tt.method, tt.target, tt.body)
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
	rec := serve(t.Context(), newTestRouter(t, idbtest.MemoryBusinessMiddleware(t), repo), http.MethodGet, "/goods/1", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), biztest.ErrStorage.Error())
}

// TestHTTPTenants 用真的数据层走一遍接口，租户由测试放进 ctx：1 号租户新建的商品，2 号（同一个业务库）和
// 3 号（别的业务库）查、改、删都是 404，列表里也没有；响应里没有租户 ID。ctx 里没有租户时响应 500，什么都读不到。
func TestHTTPTenants(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	h := newTestRouter(t, func(next http.Handler) http.Handler {
		return idbtest.Middleware(dbs)(idb.BusinessMiddleware(dbs, idb.BusinessConfig{})(next))
	}, data.NewGoodsRepo())
	owner := idbtest.Context(t, 1)

	rec := serve(owner, h, http.MethodPost, "/goods", `{"name":"Pen","price":150}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "tenant_id")
	created := rec.Body.String()
	target := fmt.Sprintf("/goods/%d", decode[service.GoodsOutput](t, rec).ID)

	for _, id := range []uint64{2, 3} {
		ctx := idbtest.Context(t, id)
		for _, req := range []struct{ method, body string }{
			{http.MethodGet, ""},
			{http.MethodPut, `{"name":"stolen","price":1}`},
			{http.MethodDelete, ""},
		} {
			rec := serve(ctx, h, req.method, target, req.body)
			assert.Equal(t, http.StatusNotFound, rec.Code, "tenant %d: %s: %s", id, req.method, rec.Body.String())
		}
		rec := serve(ctx, h, http.MethodGet, "/goods", "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.JSONEq(t, `{"items":[],"total":0,"page":1,"size":20}`, rec.Body.String(), "tenant %d", id)
	}

	rec = serve(owner, h, http.MethodGet, target, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, created, rec.Body.String(), "the goods is untouched")
	rec = serve(owner, h, http.MethodGet, "/goods", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.EqualValues(t, 1, decode[service.ListGoodsOutput](t, rec).Total)

	rec = serve(t.Context(), h, http.MethodGet, target, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code, "without a tenant nothing is read")
	assert.NotContains(t, rec.Body.String(), "Pen")

	rec = serve(owner, h, http.MethodDelete, target, "")
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}
