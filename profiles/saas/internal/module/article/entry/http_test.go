package entry

import (
	"encoding/json"
	"fmt"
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

	"github.com/qq1060656096/drugox/profiles/saas/internal/infra/tenantdb"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/service"
)

// newTestRouter 用 repo 组装 usecase、service 和 HTTP 接口，返回挂好语言协商中间件的路由。
// 和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的翻译（模块目录的 translations，测试的当前目录是 entry/）；
// 默认语言是 zh-CN。
func newTestRouter(t *testing.T, repo biz.ArticleRepo) http.Handler {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))

	r := chi.NewRouter()
	r.Use(tr.Middleware)
	NewHTTP(service.NewArticleService(biz.NewArticleUsecase(repo))).Routes(r)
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

// seed 是每个用例开始时库里的文章：ID 1、2、3。
var seed = []biz.Article{
	{Title: "First", Body: "one", Status: biz.StatusPublished},
	{Title: "Second", Body: "two", Status: biz.StatusDraft},
	{Title: "Third", Body: "three", Status: biz.StatusDraft},
}

func TestHTTP(t *testing.T) {
	tests := []struct {
		name   string
		method string
		target string
		body   string
		status int
		detail string              // 4xx 时 problem 的 detail
		errors []mvalid.FieldError // 422 时的字段错误
		check  func(t *testing.T, rec *httptest.ResponseRecorder, repo *biztest.Repo)
	}{
		{
			name: "list first page", method: http.MethodGet, target: "/articles", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, _ *biztest.Repo) {
				out := decode[service.ListOutput](t, rec)
				assert.Equal(t, int64(3), out.Total)
				assert.Equal(t, 1, out.Page, "default page")
				assert.Equal(t, 20, out.Size, "default size")
				assert.Equal(t, []uint64{3, 2, 1}, ids(out.Items), "newest first")
			},
		},
		{
			name: "list second page", method: http.MethodGet, target: "/articles?page=2&size=2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, _ *biztest.Repo) {
				out := decode[service.ListOutput](t, rec)
				assert.Equal(t, int64(3), out.Total)
				assert.Equal(t, 2, out.Page)
				assert.Equal(t, 2, out.Size)
				assert.Equal(t, []uint64{1}, ids(out.Items))
			},
		},
		{
			name: "list beyond last page", method: http.MethodGet, target: "/articles?page=9", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, _ *biztest.Repo) {
				assert.JSONEq(t, `{"items":[],"total":3,"page":9,"size":20}`, rec.Body.String())
			},
		},
		{
			name: "list page not an integer", method: http.MethodGet, target: "/articles?page=abc",
			status: http.StatusBadRequest, detail: "查询参数 page 必须是整数",
		},
		{
			name: "list size not an integer", method: http.MethodGet, target: "/articles?size=1.5",
			status: http.StatusBadRequest, detail: "查询参数 size 必须是整数",
		},
		{
			name: "list page less than 1", method: http.MethodGet, target: "/articles?page=-1",
			status: http.StatusUnprocessableEntity,
			errors: []mvalid.FieldError{{Field: "page", Rule: "min", Message: "page 不能小于 1"}},
		},
		{
			name: "list size too large", method: http.MethodGet, target: "/articles?size=101",
			status: http.StatusUnprocessableEntity,
			errors: []mvalid.FieldError{{Field: "size", Rule: "max", Message: "size 不能大于 100"}},
		},
		{
			name: "get", method: http.MethodGet, target: "/articles/2", status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, _ *biztest.Repo) {
				out := decode[service.Output](t, rec)
				assert.Equal(t, uint64(2), out.ID)
				assert.Equal(t, "Second", out.Title)
				assert.Equal(t, "two", out.Body)
				assert.Equal(t, biz.StatusDraft, out.Status)
				assert.False(t, out.CreatedAt.IsZero())
			},
		},
		{
			name: "get invalid id", method: http.MethodGet, target: "/articles/abc",
			status: http.StatusBadRequest, detail: "ID 不合法",
		},
		{
			name: "get zero id", method: http.MethodGet, target: "/articles/0",
			status: http.StatusBadRequest, detail: "ID 不合法",
		},
		{
			name: "get not found", method: http.MethodGet, target: "/articles/99",
			status: http.StatusNotFound, detail: "记录不存在",
		},
		{
			name: "get not found in english", method: http.MethodGet, target: "/articles/99?lang=en",
			status: http.StatusNotFound, detail: "Record not found",
		},
		{
			name: "create with default status", method: http.MethodPost, target: "/articles",
			body: `{"title":"Hello","body":"World"}`, status: http.StatusCreated,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, repo *biztest.Repo) {
				out := decode[service.Output](t, rec)
				assert.Equal(t, uint64(4), out.ID)
				assert.Equal(t, "/articles/4", rec.Header().Get("Location"))
				assert.Equal(t, biz.StatusDraft, out.Status)
				got, err := repo.Get(t.Context(), 4)
				require.NoError(t, err)
				assert.Equal(t, biz.Article{ID: 4, Title: "Hello", Body: "World", Status: biz.StatusDraft,
					CreatedAt: got.CreatedAt, UpdatedAt: got.UpdatedAt}, got)
			},
		},
		{
			name: "create published", method: http.MethodPost, target: "/articles",
			body: `{"title":"Hello","status":"published"}`, status: http.StatusCreated,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, _ *biztest.Repo) {
				assert.Equal(t, biz.StatusPublished, decode[service.Output](t, rec).Status)
			},
		},
		{
			name: "create without title", method: http.MethodPost, target: "/articles",
			body: `{"body":"World"}`, status: http.StatusUnprocessableEntity,
			errors: []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title 不能为空"}},
		},
		{
			name: "create with invalid fields", method: http.MethodPost, target: "/articles",
			body:   `{"title":"` + strings.Repeat("标", 201) + `","status":"deleted"}`,
			status: http.StatusUnprocessableEntity,
			errors: []mvalid.FieldError{
				{Field: "title", Rule: "max", Message: "title 长度不能超过 200 个字符"},
				{Field: "status", Rule: "oneof", Message: "status 必须是以下值之一：draft, published"},
			},
		},
		{
			name: "create with invalid json", method: http.MethodPost, target: "/articles",
			body: `{"title":`, status: http.StatusBadRequest, detail: "请求体不是合法的 JSON",
		},
		{
			name: "create with unknown field", method: http.MethodPost, target: "/articles",
			body: `{"title":"Hello","author":"me"}`, status: http.StatusBadRequest, detail: "请求体包含未知字段 author",
		},
		{
			name: "update", method: http.MethodPut, target: "/articles/1",
			body: `{"title":"First v2","body":"one v2"}`, status: http.StatusOK,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, repo *biztest.Repo) {
				out := decode[service.Output](t, rec)
				assert.Equal(t, uint64(1), out.ID)
				assert.Equal(t, "First v2", out.Title)
				assert.Equal(t, "one v2", out.Body)
				assert.Equal(t, biz.StatusDraft, out.Status, "status not given means draft")
				assert.False(t, out.CreatedAt.IsZero(), "the response is the whole article")
				got, err := repo.Get(t.Context(), 1)
				require.NoError(t, err)
				assert.Equal(t, "First v2", got.Title)
			},
		},
		{
			name: "update invalid id", method: http.MethodPut, target: "/articles/abc",
			body: `{"title":"x"}`, status: http.StatusBadRequest, detail: "ID 不合法",
		},
		{
			name: "update not found", method: http.MethodPut, target: "/articles/99",
			body: `{"title":"x"}`, status: http.StatusNotFound, detail: "记录不存在",
		},
		{
			name: "update without title", method: http.MethodPut, target: "/articles/1",
			body: `{"title":""}`, status: http.StatusUnprocessableEntity,
			errors: []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title 不能为空"}},
		},
		{
			name: "update with empty body", method: http.MethodPut, target: "/articles/1",
			status: http.StatusBadRequest, detail: "请求体不能为空",
		},
		{
			name: "delete", method: http.MethodDelete, target: "/articles/3", status: http.StatusNoContent,
			check: func(t *testing.T, rec *httptest.ResponseRecorder, repo *biztest.Repo) {
				assert.Empty(t, rec.Body.String())
				_, err := repo.Get(t.Context(), 3)
				assert.ErrorIs(t, err, biz.ErrNotFound)
			},
		},
		{
			name: "delete invalid id", method: http.MethodDelete, target: "/articles/-1",
			status: http.StatusBadRequest, detail: "ID 不合法",
		},
		{
			name: "delete not found", method: http.MethodDelete, target: "/articles/99",
			status: http.StatusNotFound, detail: "记录不存在",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			rec := serve(newTestRouter(t, repo), tt.method, tt.target, tt.body)

			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.status >= http.StatusBadRequest {
				assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
				p := decode[mhttpx.Problem](t, rec)
				assert.Equal(t, tt.detail, p.Detail)
				assert.Equal(t, tt.errors, p.Errors)
			}
			if tt.check != nil {
				tt.check(t, rec, repo)
			}
		})
	}
}

// TestHTTPStorageError 检查 biz.ArticleRepo 返回 biz.ErrNotFound 以外的错误时响应 500，响应里不带错误详情。
func TestHTTPStorageError(t *testing.T) {
	tests := []struct {
		name   string // 也是出错的操作名，见 biztest.Repo 的 FailOn
		method string
		target string
		body   string
	}{
		{name: "list", method: http.MethodGet, target: "/articles"},
		{name: "get", method: http.MethodGet, target: "/articles/1"},
		{name: "create", method: http.MethodPost, target: "/articles", body: `{"title":"Hello"}`},
		{name: "update", method: http.MethodPut, target: "/articles/1", body: `{"title":"First v2"}`},
		{name: "delete", method: http.MethodDelete, target: "/articles/1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			repo.FailOn = tt.name
			rec := serve(newTestRouter(t, repo), tt.method, tt.target, tt.body)

			require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			assert.Empty(t, decode[mhttpx.Problem](t, rec).Detail)
			assert.NotContains(t, rec.Body.String(), biztest.ErrStorage.Error(), "error details are not exposed")
		})
	}
}

// TestHTTPUnknownTenant 检查 biz.ArticleRepo 返回 tenantdb.ErrUnknownTenant（请求的租户没有租户库）时响应 400。
// 请求头里没有租户时由 app 的租户中间件响应 400，不会走到这里，见 cmd/app 的集成测试。
func TestHTTPUnknownTenant(t *testing.T) {
	for _, lang := range []struct{ query, want string }{{query: "", want: "租户不存在"}, {query: "?lang=en", want: "Unknown tenant"}} {
		t.Run(lang.want, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			repo.FailOn, repo.Err = "list", fmt.Errorf("data: %w", tenantdb.ErrUnknownTenant)
			rec := serve(newTestRouter(t, repo), http.MethodGet, "/articles"+lang.query, "")

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, lang.want, decode[mhttpx.Problem](t, rec).Detail)
		})
	}
}

// decode 把响应体按 JSON 解码成 T。
func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

// ids 返回 items 的 ID 列表。
func ids(items []service.Output) []uint64 {
	out := make([]uint64, 0, len(items))
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}
