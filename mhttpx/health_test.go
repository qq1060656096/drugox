package mhttpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestHealth(t *testing.T) {
	ok := func(context.Context) error { return nil }
	// block 在 ctx 结束前一直阻塞
	block := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	// 测试结束前不理会 ctx，一直阻塞
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	ignore := func(context.Context) error {
		<-stuck
		return nil
	}
	// 两项检查互相等待，只有并发执行才能都通过
	var arrived atomic.Int32
	met := make(chan struct{})
	meet := func(ctx context.Context) error {
		if arrived.Add(1) == 2 {
			close(met)
		}
		select {
		case <-met:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	tests := []struct {
		name       string
		checks     map[string]Check
		wantStatus int
		wantBody   string
	}{
		{
			name:       "no checks",
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"ok","checks":{}}`,
		},
		{
			name:       "all ok",
			checks:     map[string]Check{"db": ok, "redis": ok},
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"ok","checks":{"db":"ok","redis":"ok"}}`,
		},
		{
			name: "one fails",
			checks: map[string]Check{
				"db":    ok,
				"redis": func(context.Context) error { return errors.New("connection refused") },
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"status":"fail","checks":{"db":"ok","redis":"connection refused"}}`,
		},
		{
			name:       "timeout",
			checks:     map[string]Check{"db": ok, "slow": block},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"status":"fail","checks":{"db":"ok","slow":"context deadline exceeded"}}`,
		},
		{
			name:       "check ignores context",
			checks:     map[string]Check{"stuck": ignore},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"status":"fail","checks":{"stuck":"context deadline exceeded"}}`,
		},
		{
			name:       "panic",
			checks:     map[string]Check{"db": func(context.Context) error { panic("boom") }},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"status":"fail","checks":{"db":"mhttpx: health check panic: boom"}}`,
		},
		{
			name:       "concurrent",
			checks:     map[string]Check{"a": meet, "b": meet},
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"ok","checks":{"a":"ok","b":"ok"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			rec := httptest.NewRecorder()
			start := time.Now()
			health(tt.checks, 100*time.Millisecond).ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/healthz", nil))

			assert.Less(t, time.Since(start), time.Second)
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			assert.JSONEq(t, tt.wantBody, rec.Body.String())
		})
	}
}

func TestHealthDefaultTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var deadline time.Time
	h := Health(map[string]Check{"db": func(ctx context.Context) error {
		deadline, _ = ctx.Deadline()
		return nil
	}})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/healthz", nil))

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.WithinDuration(t, time.Now().Add(2*time.Second), deadline, time.Second)
}

func TestHealthNilCheck(t *testing.T) {
	assert.PanicsWithValue(t, `mhttpx: nil health check "db"`, func() {
		Health(map[string]Check{"db": nil})
	})
}
