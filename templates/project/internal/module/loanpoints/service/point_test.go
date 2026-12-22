package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// event 是测试用的一条还书消息。
var event = LoanReturnedEvent{LoanID: "L-1001", Reader: "R-1"}

// newService 启动用 handler 处理请求的积分接口，返回调用它的 PointService。
func newService(t *testing.T, token string, handler http.HandlerFunc) *PointService {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	s, err := NewPointService(Config{URL: srv.URL + "/points", Token: token})
	require.NoError(t, err)
	return s
}

// TestHandleLoanReturned 检查发给接口的请求。
func TestHandleLoanReturned(t *testing.T) {
	s := newService(t, "secret", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/points", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
		assert.JSONEq(t, `{"loan_id":"L-1001","reader":"R-1"}`, string(body))
		_, _ = io.WriteString(w, `{"code":0}`)
	})
	require.NoError(t, s.HandleLoanReturned(t.Context(), &event))
}

// TestHandleLoanReturnedReplies 检查接口的各种响应：只有 2xx 加 code 0 是成功，内容被拒绝的是 ErrRejected，其他的可以重试。
func TestHandleLoanReturnedReplies(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		body     string
		wantErr  string
		rejected bool
	}{
		{name: "success", status: 200, body: `{"code":0,"msg":"ok"}`},
		{name: "rejected", status: 422, body: `{"code":1002,"msg":"reader not found"}`, wantErr: "reader not found", rejected: true},
		{name: "bad request", status: 400, wantErr: "status 400", rejected: true},
		{name: "business failure", status: 200, body: `{"code":5000,"msg":"busy"}`, wantErr: "code 5000"},
		{name: "server error", status: 503, wantErr: "status 503"},
		{name: "wrong token", status: 401, wantErr: "status 401"},
		{name: "wrong path", status: 404, wantErr: "status 404"},
		{name: "redirect to a login page", status: 302, wantErr: "status 302"},
		{name: "html instead of json", status: 200, body: "<html>login</html>", wantErr: "unexpected points api reply"},
		{name: "no code", status: 200, body: `{}`, wantErr: "unexpected points api reply"},
		{name: "long reply is cut", status: 500, body: strings.Repeat("x", 4096), wantErr: "status 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newService(t, "", func(w http.ResponseWriter, r *http.Request) {
				assert.Empty(t, r.Header.Get("Authorization"), "no token is configured")
				if tt.status == http.StatusFound {
					w.Header().Set("Location", "/login")
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			err := s.HandleLoanReturned(t.Context(), &event)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.rejected, errors.Is(err, ErrRejected), "%v", err)
			assert.Less(t, len(err.Error()), 1024)
		})
	}
}

// TestHandleLoanReturnedFailures 检查缺字段的消息不调用接口，超时和连不上可以重试。
func TestHandleLoanReturnedFailures(t *testing.T) {
	s := newService(t, "", func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // 读完请求体，客户端断开时 r.Context() 才会结束
		<-r.Context().Done()
	})
	_, ok := errors.AsType[*mvalid.Error](s.HandleLoanReturned(t.Context(), &LoanReturnedEvent{Reader: "R-1"}))
	assert.True(t, ok, "loan_id is required")

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := s.HandleLoanReturned(ctx, &event)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.NotErrorIs(t, err, ErrRejected)

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	s, err = NewPointService(Config{URL: down.URL})
	require.NoError(t, err)
	err = s.HandleLoanReturned(t.Context(), &event)
	require.ErrorContains(t, err, "call points api")
	assert.NotErrorIs(t, err, ErrRejected)
}

// TestNewPointServiceURL 检查地址不对时启动失败。
func TestNewPointServiceURL(t *testing.T) {
	for _, u := range []string{"", "points.internal/add", "ftp://points.internal", "http://"} {
		_, err := NewPointService(Config{URL: u})
		require.ErrorContains(t, err, "loanpoints.url", "%q", u)
	}
}
