package mhttpx

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlog"
)

// addTenant 是在里层给日志加字段 tenant 的中间件，像鉴权中间件认出租户后那样。
func addTenant(tenant string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(WithLogAttrs(r.Context(), slog.String("tenant", tenant))))
		})
	}
}

// TestWithLogAttrs 检查里层加的字段，里层的日志、外层的访问日志和 panic 日志都带上，每条正好一次；
// AccessLog、Recoverer 哪个在外面、加字段的中间件夹在它们中间时都一样。
func TestWithLogAttrs(t *testing.T) {
	var buf bytes.Buffer
	l := newLogger(&buf)
	access, recoverer, tenant := AccessLog(l), Recoverer(l), addTenant("acme")
	ok := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { l.InfoContext(r.Context(), "handling") })
	fail := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok(w, r)
		panic("boom")
	})
	tests := []struct {
		name string
		h    http.Handler
		want []string // 按先后顺序的日志消息
	}{
		{"both outside", access(recoverer(tenant(ok))), []string{"handling", "http request"}},
		{"both outside, panic", access(recoverer(tenant(fail))), []string{"handling", "http handler panic", "http request"}},
		{"access log inside", recoverer(tenant(access(ok))), []string{"handling", "http request"}},
		{"recoverer inside, panic", access(tenant(recoverer(fail))), []string{"handling", "http handler panic", "http request"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf.Reset()
			tt.h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
			var got []string
			for line := range strings.Lines(buf.String()) {
				assert.Equal(t, 1, strings.Count(line, `"tenant":"acme"`), line)
			}
			for _, rec := range logRecords(t, &buf) {
				got = append(got, rec["msg"].(string))
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestWithLogAttrsPerRequest 检查字段只在加它的那次请求里，不会带到别的请求；同一次请求里几个 goroutine 可以同时加。
func TestWithLogAttrsPerRequest(t *testing.T) {
	var buf bytes.Buffer
	h := AccessLog(newLogger(&buf))(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/a" {
			return
		}
		var wg sync.WaitGroup
		for _, key := range []string{"k1", "k2", "k3"} {
			wg.Go(func() { WithLogAttrs(r.Context(), slog.Bool(key, true)) })
		}
		wg.Wait()
	}))
	for _, path := range []string{"/a", "/b"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	records := logRecords(t, &buf)
	require.Len(t, records, 2)
	for _, key := range []string{"k1", "k2", "k3"} {
		assert.Equal(t, true, records[0][key], key)
		assert.NotContains(t, records[1], key)
	}
}

// TestWithLogAttrsWithoutMiddleware 检查外面没有 AccessLog、Recoverer 时和 mlog.WithAttrs 相同。
func TestWithLogAttrsWithoutMiddleware(t *testing.T) {
	ctx := WithLogAttrs(mlog.WithAttrs(context.Background(), slog.String("a", "1")), slog.String("b", "2"))
	assert.Equal(t, []slog.Attr{slog.String("a", "1"), slog.String("b", "2")}, mlog.AttrsFromContext(ctx))
}
