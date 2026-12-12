package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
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

// fakeTopic 记录发送的消息，返回固定的结果或错误，代替 *mqueue.Topic。
type fakeTopic struct {
	msgs []mqueue.Message
	err  error
}

func (f *fakeTopic) Publish(_ context.Context, msgs ...mqueue.Message) ([]mqueue.PublishResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.msgs = append(f.msgs, msgs...)
	return []mqueue.PublishResult{{Partition: 2, Position: "41"}}, nil
}

func TestHandleReceive(t *testing.T) {
	tr := newTranslator(t)

	tests := []struct {
		name       string
		lang       string
		source     string
		body       string
		publishErr error
		status     int
		detail     string            // 400 时响应的 detail
		fieldErr   mvalid.FieldError // 422 时的字段错误
	}{
		{name: "accepted", lang: "en", source: "github", body: `{"action":"opened"}`, status: http.StatusAccepted},
		{name: "not json is accepted too", lang: "en", source: "github", body: "a=1", status: http.StatusAccepted},
		{name: "empty body", lang: "en", source: "github", status: http.StatusBadRequest, detail: "Webhook body is empty"},
		{name: "empty body in chinese", lang: "zh-CN", source: "github", status: http.StatusBadRequest, detail: "webhook 的请求体为空"},
		{name: "body too large", lang: "en", source: "github", body: strings.Repeat("a", maxBody+1), status: http.StatusBadRequest,
			detail: "Webhook body must not exceed 524288 bytes"},
		{name: "body too large in chinese", lang: "zh-CN", source: "github", body: strings.Repeat("a", maxBody+1), status: http.StatusBadRequest,
			detail: "webhook 的请求体不能超过 524288 字节"},
		{name: "source too long", lang: "en", source: strings.Repeat("s", 65), body: "{}", status: http.StatusUnprocessableEntity,
			fieldErr: mvalid.FieldError{Field: "source", Rule: "max", Message: "source length must be at most 64"}},
		{name: "publish failed", lang: "en", source: "github", body: "{}", publishErr: errors.New("disk full"), status: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			topic := &fakeTopic{err: tt.publishErr}
			r := chi.NewRouter()
			r.Post("/webhooks/{source}", mhttpx.Handle(handleReceive(topic)))
			req := httptest.NewRequest(http.MethodPost, "/webhooks/"+tt.source, strings.NewReader(tt.body))
			req = req.WithContext(mlang.WithLanguage(mlang.WithTranslator(req.Context(), tr), tt.lang))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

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
				assert.Empty(t, topic.msgs, "nothing is published")
				return
			}
			var resp receiveResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, receiveResponse{Partition: 2, Position: "41"}, resp)
			assert.Equal(t, []mqueue.Message{{Key: tt.source, Value: []byte(tt.body)}}, topic.msgs)
		})
	}
}
