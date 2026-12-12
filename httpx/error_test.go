package httpx

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteError(t *testing.T) {
	fields := []FieldError{{Field: "name", Rule: "required", Message: "name is required"}}
	tests := []struct {
		name     string
		err      error
		want     Problem
		wantBody string // 为空时不检查原始响应体
		wantLog  string // 期望的日志级别，为空表示不记录
	}{
		{
			name: "bad request",
			err:  BadRequest("Bad input"),
			want: Problem{Status: http.StatusBadRequest, Title: "Bad Request", Detail: "Bad input"},
		},
		{
			name: "unauthorized",
			err:  Unauthorized("Login first"),
			want: Problem{Status: http.StatusUnauthorized, Title: "Unauthorized", Detail: "Login first"},
		},
		{
			name: "forbidden",
			err:  Forbidden("No access"),
			want: Problem{Status: http.StatusForbidden, Title: "Forbidden", Detail: "No access"},
		},
		{
			name: "not found",
			err:  NotFound("Article not found"),
			want: Problem{Status: http.StatusNotFound, Title: "Not Found", Detail: "Article not found"},
		},
		{
			name: "conflict",
			err:  Conflict("Slug exists"),
			want: Problem{Status: http.StatusConflict, Title: "Conflict", Detail: "Slug exists"},
		},
		{
			name: "custom with code",
			err:  NewError(http.StatusPaymentRequired, "billing.overdue", "Pay first"),
			want: Problem{Status: http.StatusPaymentRequired, Title: "Payment Required", Detail: "Pay first", Code: "billing.overdue"},
		},
		{
			name: "wrapped",
			err:  fmt.Errorf("load article: %w", NotFound("Article not found")),
			want: Problem{Status: http.StatusNotFound, Title: "Not Found", Detail: "Article not found"},
		},
		{
			name:     "internal cause not exposed",
			err:      &Error{Status: http.StatusBadRequest, Detail: "Bad input", Err: errors.New("secret cause")},
			want:     Problem{Status: http.StatusBadRequest, Title: "Bad Request", Detail: "Bad input"},
			wantBody: `{"type":"about:blank","title":"Bad Request","status":400,"detail":"Bad input","instance":"/articles"}`,
			wantLog:  "DEBUG",
		},
		{
			name:    "5xx error logged",
			err:     &Error{Status: http.StatusServiceUnavailable, Detail: "Try later", Err: errors.New("secret cause")},
			want:    Problem{Status: http.StatusServiceUnavailable, Title: "Service Unavailable", Detail: "Try later"},
			wantLog: "ERROR",
		},
		{
			name:    "invalid status is 500",
			err:     NewError(http.StatusOK, "", "Oops"),
			want:    Problem{Status: http.StatusInternalServerError, Title: "Internal Server Error", Detail: "Oops"},
			wantLog: "ERROR",
		},
		{
			name: "validation",
			err:  &ValidationError{Fields: fields},
			want: Problem{Status: http.StatusUnprocessableEntity, Title: "Unprocessable Entity", Errors: fields},
		},
		{
			name:     "unknown error",
			err:      errors.New("dial tcp 10.0.0.1:3306: secret cause"),
			want:     Problem{Status: http.StatusInternalServerError, Title: "Internal Server Error"},
			wantBody: `{"type":"about:blank","title":"Internal Server Error","status":500,"instance":"/articles"}`,
			wantLog:  "ERROR",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDefaultLog(t)
			r := httptest.NewRequest(http.MethodPost, "/articles", nil)
			rec := httptest.NewRecorder()
			WriteError(rec, r, tt.err)

			tt.want.Type = "about:blank"
			tt.want.Instance = "/articles"
			assert.Equal(t, tt.want.Status, rec.Code)
			assert.Equal(t, tt.want, decodeProblem(t, rec))
			if tt.wantBody != "" {
				assert.JSONEq(t, tt.wantBody, rec.Body.String())
			}

			records := logRecords(t, logs)
			if tt.wantLog == "" {
				assert.Empty(t, records)
				return
			}
			require.Len(t, records, 1)
			assert.Equal(t, tt.wantLog, records[0]["level"])
			errAttr, ok := records[0]["error"].(map[string]any)
			require.True(t, ok, "the error field should be an mlog.Err group")
			assert.Equal(t, tt.err.Error(), errAttr["msg"])
			assert.NotEmpty(t, errAttr["type"])
			assert.Equal(t, http.MethodPost, records[0]["method"])
			assert.Equal(t, "/articles", records[0]["path"])
		})
	}
}

func TestErrorString(t *testing.T) {
	cause := errors.New("no rows")
	tests := []struct {
		name string
		err  *Error
		want string
	}{
		{name: "status only", err: &Error{Status: 404}, want: "httpx: status 404"},
		{name: "detail", err: NotFound("Article not found"), want: "httpx: status 404: Article not found"},
		{name: "code", err: NewError(409, "article.slug_exists", "Slug exists"), want: "httpx: status 409 (article.slug_exists): Slug exists"},
		{name: "cause", err: &Error{Status: 404, Detail: "Article not found", Err: cause}, want: "httpx: status 404: Article not found: no rows"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.err.Error())
		})
	}

	err := &Error{Status: 404, Err: cause}
	assert.ErrorIs(t, err, cause)
	assert.Equal(t, cause, err.Unwrap())
}

func TestValidationErrorString(t *testing.T) {
	err := &ValidationError{Fields: []FieldError{
		{Field: "name", Rule: "required"},
		{Field: "author.email", Rule: "email"},
	}}
	assert.Equal(t, "httpx: validation failed: name (required), author.email (email)", err.Error())
}

func TestHandle(t *testing.T) {
	tests := []struct {
		name       string
		h          HandlerFunc
		wantStatus int
		wantBody   string
	}{
		{
			name: "ok",
			h: func(w http.ResponseWriter, _ *http.Request) error {
				return WriteJSON(w, http.StatusCreated, map[string]int{"id": 1})
			},
			wantStatus: http.StatusCreated,
			wantBody:   `{"id":1}`,
		},
		{
			name: "error",
			h: func(http.ResponseWriter, *http.Request) error {
				return NotFound("Article not found")
			},
			wantStatus: http.StatusNotFound,
			wantBody:   `{"type":"about:blank","title":"Not Found","status":404,"detail":"Article not found","instance":"/articles/1"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Handle(tt.h).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/articles/1", nil))
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.JSONEq(t, tt.wantBody, rec.Body.String())
		})
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	require.NoError(t, WriteJSON(rec, http.StatusAccepted, map[string]string{"status": "queued"}))
	assert.Equal(t, http.StatusAccepted, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"status":"queued"}`, rec.Body.String())
}

func TestWriteJSONEncodeError(t *testing.T) {
	logs := captureDefaultLog(t)
	h := Handle(func(w http.ResponseWriter, _ *http.Request) error {
		return WriteJSON(w, http.StatusOK, make(chan int))
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/articles", nil))

	// 编码失败时什么都没写，Handle 能正常写 500
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "Internal Server Error", decodeProblem(t, rec).Title)
	assert.Contains(t, logs.String(), "httpx: encode json")
}
