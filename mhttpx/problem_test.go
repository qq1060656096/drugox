package mhttpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/qq1060656096/drugox/mvalid"
)

func TestWriteProblem(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		p    Problem
		want Problem
	}{
		{
			name: "defaults",
			ctx:  t.Context(),
			p:    Problem{Status: http.StatusNotFound, Detail: "Article not found"},
			want: Problem{
				Type: "about:blank", Title: "Not Found", Status: http.StatusNotFound,
				Detail: "Article not found", Instance: "/articles/42",
			},
		},
		{
			name: "zero status is 500",
			ctx:  t.Context(),
			p:    Problem{},
			want: Problem{Type: "about:blank", Title: "Internal Server Error", Status: http.StatusInternalServerError, Instance: "/articles/42"},
		},
		{
			name: "request id from context",
			ctx:  context.WithValue(t.Context(), requestIDKey{}, "req-1"),
			p:    Problem{Status: http.StatusConflict},
			want: Problem{Type: "about:blank", Title: "Conflict", Status: http.StatusConflict, Instance: "/articles/42", RequestID: "req-1"},
		},
		{
			name: "title translated",
			ctx:  zhContext(t),
			p:    Problem{Status: http.StatusUnprocessableEntity},
			want: Problem{Type: "about:blank", Title: "请求数据校验失败", Status: http.StatusUnprocessableEntity, Instance: "/articles/42"},
		},
		{
			name: "fields kept",
			ctx:  context.WithValue(t.Context(), requestIDKey{}, "req-1"),
			p: Problem{
				Type: "https://example.com/probs/out-of-credit", Title: "Out of credit", Status: http.StatusForbidden,
				Detail: "Balance is 30", Instance: "/account/1/msgs/abc", Code: "credit", RequestID: "given",
				Errors: []mvalid.FieldError{{Field: "amount", Rule: "max", Message: "amount must be at most 30"}},
			},
			want: Problem{
				Type: "https://example.com/probs/out-of-credit", Title: "Out of credit", Status: http.StatusForbidden,
				Detail: "Balance is 30", Instance: "/account/1/msgs/abc", Code: "credit", RequestID: "given",
				Errors: []mvalid.FieldError{{Field: "amount", Rule: "max", Message: "amount must be at most 30"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(tt.ctx, http.MethodGet, "/articles/42?x=1", nil)
			rec := httptest.NewRecorder()
			WriteProblem(rec, r, tt.p)
			assert.Equal(t, tt.want.Status, rec.Code)
			assert.Equal(t, tt.want, decodeProblem(t, rec))
		})
	}
}

func TestWriteProblemOmitsEmptyExtensions(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/articles/42", nil)
	rec := httptest.NewRecorder()
	WriteProblem(rec, r, Problem{Status: http.StatusNotFound})
	assert.JSONEq(t, `{"type":"about:blank","title":"Not Found","status":404,"instance":"/articles/42"}`, rec.Body.String())
}

func TestWriteProblemWWWAuthenticate(t *testing.T) {
	tests := []struct {
		name   string
		status int
		preset string // 写之前已经设置的 WWW-Authenticate
		want   string
	}{
		{name: "401 default", status: http.StatusUnauthorized, want: "Bearer"},
		{name: "401 preset kept", status: http.StatusUnauthorized, preset: `Bearer error="invalid_token"`, want: `Bearer error="invalid_token"`},
		{name: "403 none", status: http.StatusForbidden, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if tt.preset != "" {
				rec.Header().Set("WWW-Authenticate", tt.preset)
			}
			WriteProblem(rec, httptest.NewRequest(http.MethodGet, "/me", nil), Problem{Status: tt.status})
			assert.Equal(t, tt.want, rec.Header().Get("WWW-Authenticate"))
		})
	}
}
