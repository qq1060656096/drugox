package entry

import (
	"encoding/json"
	"log/slog"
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

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/service"
)

// newService 用内存里的队列 q 组装 usecase 和 service。
func newService(q *biztest.Queue) *service.WebhookService {
	return service.NewWebhookService(biz.NewWebhookUsecase(q, slog.New(slog.DiscardHandler)))
}

// newTestRouter 用 q 组装 service 和 HTTP 接口，返回挂好语言协商中间件的路由。
// 和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的翻译（模块目录的 translations，测试的当前目录是 entry/）；
// 默认语言是 zh-CN。
func newTestRouter(t *testing.T, q *biztest.Queue) http.Handler {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))

	r := chi.NewRouter()
	r.Use(tr.Middleware)
	NewHTTP(newService(q)).Routes(r)
	return r
}

func TestHTTPReceive(t *testing.T) {
	tests := []struct {
		name     string
		lang     string
		source   string
		body     string
		fail     bool
		status   int
		detail   string            // 400 时响应的 detail
		fieldErr mvalid.FieldError // 422 时的字段错误
	}{
		{name: "accepted", lang: "en", source: "github", body: `{"action":"opened"}`, status: http.StatusAccepted},
		{name: "not json is accepted too", lang: "en", source: "github", body: "a=1", status: http.StatusAccepted},
		{name: "empty body", lang: "en", source: "github", status: http.StatusBadRequest, detail: "Webhook body is empty"},
		{name: "empty body in chinese", lang: "zh-CN", source: "github", status: http.StatusBadRequest, detail: "webhook 的请求体为空"},
		{name: "body too large", lang: "en", source: "github", body: strings.Repeat("a", MaxBody+1), status: http.StatusBadRequest,
			detail: "Webhook body must not exceed 524288 bytes"},
		{name: "body too large in chinese", lang: "zh-CN", source: "github", body: strings.Repeat("a", MaxBody+1), status: http.StatusBadRequest,
			detail: "webhook 的请求体不能超过 524288 字节"},
		{name: "source too long", lang: "en", source: strings.Repeat("s", 65), body: "{}", status: http.StatusUnprocessableEntity,
			fieldErr: mvalid.FieldError{Field: "source", Rule: "max", Message: "source length must be at most 64"}},
		{name: "queue fails", lang: "en", source: "github", body: "{}", fail: true, status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &biztest.Queue{Fail: tt.fail}
			req := httptest.NewRequest(http.MethodPost, "/webhooks/"+tt.source+"?lang="+tt.lang, strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			newTestRouter(t, q).ServeHTTP(rec, req)

			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.status != http.StatusAccepted {
				var p mhttpx.Problem
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
				if tt.detail != "" {
					assert.Equal(t, tt.detail, p.Detail)
				}
				if tt.fieldErr.Field != "" {
					assert.Equal(t, []mvalid.FieldError{tt.fieldErr}, p.Errors)
				}
				assert.Empty(t, q.Events(), "nothing is published")
				return
			}
			assert.JSONEq(t, `{"partition":0,"position":"0"}`, rec.Body.String())
			assert.Equal(t, []biz.Event{{Source: tt.source, Body: []byte(tt.body)}}, q.Events())
		})
	}
}
