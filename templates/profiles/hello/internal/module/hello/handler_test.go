package hello

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"
)

// newTranslator 创建支持 en、zh-CN 的翻译器，和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的翻译。
func newTranslator(t *testing.T) *mlang.Translator {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(Module().Translations))
	return tr
}

// TestHandleGet 检查 GET /hello 按请求的语言问候，名字太长时响应 422。
func TestHandleGet(t *testing.T) {
	tr := newTranslator(t)
	r := chi.NewRouter()
	Module().Routes(r, nil)

	tests := []struct {
		name    string
		lang    string
		param   string // 查询参数 name，为空时不传
		status  int
		message string // 200 时响应的 message
		errMsg  string // 422 时字段 name 的提示语
	}{
		{name: "default name", lang: "en", status: http.StatusOK, message: "Hi, World!"},
		{name: "english", lang: "en", param: "Gopher", status: http.StatusOK, message: "Hi, Gopher!"},
		{name: "chinese default name", lang: "zh-CN", status: http.StatusOK, message: "你好，World！"},
		{name: "chinese", lang: "zh-CN", param: "张三", status: http.StatusOK, message: "你好，张三！"},
		{name: "64 characters", lang: "zh-CN", param: strings.Repeat("好", 64), status: http.StatusOK, message: "你好，" + strings.Repeat("好", 64) + "！"},
		{name: "name too long", lang: "en", param: strings.Repeat("a", 65), status: http.StatusUnprocessableEntity, errMsg: "name length must be at most 64"},
		{name: "name too long in chinese", lang: "zh-CN", param: strings.Repeat("a", 65), status: http.StatusUnprocessableEntity, errMsg: "name 长度不能超过 64 个字符"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := "/hello"
			if tt.param != "" {
				target += "?" + url.Values{"name": {tt.param}}.Encode()
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req = req.WithContext(mlang.WithLanguage(mlang.WithTranslator(req.Context(), tr), tt.lang))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.status != http.StatusOK {
				assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
				var p mhttpx.Problem
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
				assert.Equal(t, []mvalid.FieldError{{Field: "name", Rule: "max", Message: tt.errMsg}}, p.Errors)
				return
			}
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			var resp getResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, tt.message, resp.Message)
		})
	}
}
