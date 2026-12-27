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

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz/biztest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/sms"
)

// fixture 是 HTTP 接口：内存里的仓储、能拨的时钟，验证码由 sms.NewLog 打在 log 里，和正式的一样。
type fixture struct {
	router http.Handler
	uc     *biz.CodeUsecase
	repo   *biztest.Repo
	clock  *biztest.Clock
	log    *bytes.Buffer
}

// newFixture 组装 fixture。和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的（测试的当前目录是 entry/），
// 默认语言是 zh-CN。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))

	f := &fixture{
		repo:  biztest.NewRepo(),
		clock: biztest.NewClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)),
		log:   new(bytes.Buffer),
	}
	f.uc = biz.NewCodeUsecase(f.repo, sms.NewLog(slog.New(slog.NewJSONHandler(f.log, nil)), nil), biz.WithClock(f.clock.Now))
	r := chi.NewRouter()
	r.Use(tr.Middleware, iscopetest.MemoryMiddleware)
	NewHTTP(service.NewCodeService(f.uc)).Routes(r)
	f.router = r
	return f
}

// post 把 body 发给发验证码的接口。
func (f *fixture) post(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/public/sms/send-code", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// problem 解码出错的响应体。
func problem(t *testing.T, rec *httptest.ResponseRecorder) mhttpx.Problem {
	t.Helper()
	var p mhttpx.Problem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p), rec.Body.String())
	return p
}

// TestSendCode 检查发成功响应 200 和 {}：日志里有验证码，拿它能验过；响应里没有。
func TestSendCode(t *testing.T) {
	f := newFixture(t)
	rec := f.post(`{"mobile": "138 0000 0000", "purpose": 1}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, `{}`, rec.Body.String(), "the code is not in the response")

	var line struct{ Msg, Contact, Code string }
	require.NoError(t, json.Unmarshal(f.log.Bytes(), &line), f.log.String())
	assert.Equal(t, "verification code", line.Msg)
	assert.Equal(t, "13800000000", line.Contact)
	id, err := f.uc.CheckCode(t.Context(), "13800000000", biz.PurposeRegister, line.Code)
	require.NoError(t, err)
	assert.EqualValues(t, 1, id)
}

// TestSendCodeTooFrequent 检查 60 秒内再发响应 429 和 TOO_MANY_ATTEMPTS，手机号换个写法也算同一个号；60 秒后能再发。
func TestSendCodeTooFrequent(t *testing.T) {
	f := newFixture(t)
	require.Equal(t, http.StatusOK, f.post(`{"mobile": "138 0000 0000", "purpose": 1}`).Code)

	rec := f.post(`{"mobile": "+86 138-0000-0000", "purpose": 1}`)
	require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	p := problem(t, rec)
	assert.Equal(t, "TOO_MANY_ATTEMPTS", p.Code)
	assert.Equal(t, "操作太频繁，请稍后再试", p.Detail)
	assert.Len(t, f.repo.All(), 1)

	f.clock.Advance(biz.SendInterval)
	require.Equal(t, http.StatusOK, f.post(`{"mobile": "13800000000", "purpose": 1}`).Code)
}

// TestSendCodeInvalid 检查内容不对响应 422，errors 里一项一个字段，提示语是中文的，不存也不发。
func TestSendCodeInvalid(t *testing.T) {
	mobileErr := mvalid.FieldError{Field: "mobile", Rule: "mobile", Message: "手机号格式不对"}
	purposeErr := mvalid.FieldError{Field: "purpose", Rule: "oneof", Message: "purpose 必须是以下值之一：1"}
	regionErr := mvalid.FieldError{Field: "mobile", Rule: "region", Message: "暂不支持这个地区的手机号"}
	for _, tt := range []struct {
		name string
		body string
		want []mvalid.FieldError
	}{
		{"bad mobile", `{"mobile": "1380000", "purpose": 1}`, []mvalid.FieldError{mobileErr}},
		{"purpose not open", `{"mobile": "13800000000", "purpose": 2}`, []mvalid.FieldError{purposeErr}},
		{"both missing", `{}`, []mvalid.FieldError{mobileErr, purposeErr}},
		{"region not supported", `{"mobile": "+44 7911 123456", "purpose": 1}`, []mvalid.FieldError{regionErr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			rec := f.post(tt.body)
			require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
			assert.Equal(t, tt.want, problem(t, rec).Errors)
			assert.Empty(t, f.repo.All())
			assert.Empty(t, f.log.String())
		})
	}
}

// TestSendCodeBadBody 检查请求体不是 JSON、有不认识的字段时响应 400。
func TestSendCodeBadBody(t *testing.T) {
	for _, tt := range []struct{ name, body string }{
		{"not json", `mobile=13800000000&purpose=1`},
		{"unknown field", `{"mobile": "13800000000", "purpose": 1, "contact_type": 1}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := newFixture(t).post(tt.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
}

// TestSendCodeStorageError 检查库出错时响应 500，响应里不带内部的错误，验证码没有发出去。
func TestSendCodeStorageError(t *testing.T) {
	f := newFixture(t)
	f.repo.FailOn = "save"
	rec := f.post(`{"mobile": "13800000000", "purpose": 1}`)
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), biztest.ErrStorage.Error())
	assert.Empty(t, f.log.String())
}
