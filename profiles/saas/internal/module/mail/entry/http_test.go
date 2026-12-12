package entry

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/service"
)

// newService 用内存里的队列 q 和 mailer 组装 usecase 和 service。
func newService(q *biztest.Queue, mailer *biztest.Mailer) *service.MailService {
	return service.NewMailService(biz.NewMailUsecase(q, mailer))
}

// newTestRouter 用 q 组装 service 和 HTTP 接口，返回挂好语言协商中间件的路由。
// 和 app 一样加载 mhttpx、mvalid 的翻译（本模块没有自己的翻译），默认语言是 zh-CN。
func newTestRouter(t *testing.T, q *biztest.Queue) http.Handler {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))

	r := chi.NewRouter()
	r.Use(tr.Middleware)
	NewHTTP(newService(q, &biztest.Mailer{})).Routes(r)
	return r
}

func TestHTTPSend(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		fail     bool
		status   int
		fieldErr mvalid.FieldError // 422 时的字段错误
	}{
		{name: "accepted", body: `{"to":"gopher@example.com","subject":"Hello","body":"Hi"}`, status: http.StatusAccepted},
		{name: "not json", body: `to=gopher`, status: http.StatusBadRequest},
		{name: "unknown field", body: `{"to":"gopher@example.com","subject":"Hello","cc":"x@example.com"}`, status: http.StatusBadRequest},
		{name: "invalid address in chinese", body: `{"to":"gopher","subject":"Hello"}`, status: http.StatusUnprocessableEntity,
			fieldErr: mvalid.FieldError{Field: "to", Rule: "email", Message: "to 必须是有效的邮箱地址"}},
		{name: "queue fails", body: `{"to":"gopher@example.com","subject":"Hello"}`, fail: true, status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &biztest.Queue{Fail: tt.fail}
			req := httptest.NewRequest(http.MethodPost, "/mails", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			newTestRouter(t, q).ServeHTTP(rec, req)

			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			if tt.status != http.StatusAccepted {
				if tt.fieldErr.Field != "" {
					var p mhttpx.Problem
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
					assert.Equal(t, []mvalid.FieldError{tt.fieldErr}, p.Errors)
				}
				assert.Empty(t, q.Mails(), "nothing is queued")
				return
			}
			assert.JSONEq(t, `{"partition":0,"position":"0"}`, rec.Body.String())
			assert.Equal(t, []biz.Mail{{To: "gopher@example.com", Subject: "Hello", Body: "Hi"}}, q.Mails())
		})
	}
}
