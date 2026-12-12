package mtenant

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	// errUnexpected 表示调用了不应该被调用的识别方式。
	errUnexpected = errors.New("unexpected resolver call")
	// never 是不应该被调用的识别方式，被调用时返回 errUnexpected。
	never = fail(errUnexpected)
)

// static 返回固定结果的识别方式。
func static(id string, ok bool) Resolver {
	return ResolverFunc(func(*http.Request) (string, bool, error) {
		return id, ok, nil
	})
}

// fail 返回总是返回 err 的识别方式。
func fail(err error) Resolver {
	return ResolverFunc(func(*http.Request) (string, bool, error) {
		return "", false, err
	})
}

// result 记录一次请求经过中间件后的结果。
type result struct {
	nextCalled bool
	id         string // next 从 ctx 里取到的租户 ID
	hasID      bool
	err        error // 传给 OnError 的错误
}

// serve 用 resolvers 和 opts 构造中间件处理 r，返回处理结果。
func serve(t *testing.T, r *http.Request, resolvers []Resolver, opts ...Option) result {
	t.Helper()
	var res result
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		res.nextCalled = true
		res.id, res.hasID = IDFromContext(r.Context())
	})
	opts = append(opts, OnError(func(_ http.ResponseWriter, _ *http.Request, err error) {
		res.err = err
	}))
	Middleware(resolvers, opts...)(next).ServeHTTP(httptest.NewRecorder(), r)
	return res
}

func TestMiddleware(t *testing.T) {
	errBoom := errors.New("boom")

	tests := []struct {
		name      string
		resolvers []Resolver
		required  bool
		wantID    string // 为空表示 ctx 里没有租户 ID
		wantNext  bool
		wantErr   error
	}{
		{name: "no resolvers", wantNext: true},
		{name: "no resolvers required", required: true, wantErr: ErrNotFound},
		{name: "not resolved", resolvers: []Resolver{static("", false)}, wantNext: true},
		{name: "not resolved required", resolvers: []Resolver{static("", false)}, required: true, wantErr: ErrNotFound},
		{name: "resolved", resolvers: []Resolver{static("acme", true)}, wantNext: true, wantID: "acme"},
		{name: "resolved required", resolvers: []Resolver{static("acme", true)}, required: true, wantNext: true, wantID: "acme"},
		{
			name:      "first hit wins",
			resolvers: []Resolver{static("acme", true), never},
			wantNext:  true, wantID: "acme",
		},
		{
			name:      "falls through misses",
			resolvers: []Resolver{static("", false), static("globex", true), never},
			wantNext:  true, wantID: "globex",
		},
		{
			name:      "invalid id",
			resolvers: []Resolver{static("acme.com", true), never},
			wantErr:   ErrInvalidID,
		},
		{name: "empty id reported as ok", resolvers: []Resolver{static("", true)}, wantErr: ErrInvalidID},
		{
			name:      "resolver error",
			resolvers: []Resolver{static("", false), fail(errBoom), never},
			wantErr:   errBoom,
		},
		{
			name:      "resolver error before hit",
			resolvers: []Resolver{fail(errBoom), static("acme", true)},
			wantErr:   errBoom,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			got := serve(t, r, tt.resolvers, Required(tt.required))
			if tt.wantErr != nil {
				require.ErrorIs(t, got.err, tt.wantErr)
				assert.False(t, got.nextCalled)
				return
			}
			require.NoError(t, got.err)
			assert.Equal(t, tt.wantNext, got.nextCalled)
			assert.Equal(t, tt.wantID, got.id)
			assert.Equal(t, tt.wantID != "", got.hasID)
		})
	}
}

// TestMiddlewareChain 按 doc.go 的组合示例：凭证优先，其次子域名，最后请求头。
func TestMiddlewareChain(t *testing.T) {
	resolvers := []Resolver{
		Credential(func(r *http.Request) (string, bool) {
			id, ok := r.Context().Value(tenantKey{}).(string)
			return id, ok
		}),
		Subdomain("example.com"),
		Header("X-Tenant-ID"),
	}

	tests := []struct {
		name   string
		target string
		header string
		cred   string
		wantID string
	}{
		{name: "credential first", target: "http://sub.example.com/", header: "hdr", cred: "cred", wantID: "cred"},
		{name: "subdomain second", target: "http://sub.example.com/", header: "hdr", wantID: "sub"},
		{name: "header last", target: "http://example.com/", header: "hdr", wantID: "hdr"},
		{name: "none", target: "http://example.com/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tt.target, nil)
			if tt.header != "" {
				r.Header.Set("X-Tenant-ID", tt.header)
			}
			if tt.cred != "" {
				r = r.WithContext(context.WithValue(r.Context(), tenantKey{}, tt.cred))
			}
			got := serve(t, r, resolvers)
			require.NoError(t, got.err)
			assert.True(t, got.nextCalled)
			assert.Equal(t, tt.wantID, got.id)
		})
	}
}

func TestMiddlewareDefaultOnError(t *testing.T) {
	tests := []struct {
		name      string
		resolvers []Resolver
		opts      []Option
		wantBody  string
	}{
		{name: "not found", opts: []Option{Required(true)}, wantBody: "mtenant: not found\n"},
		{name: "invalid id", resolvers: []Resolver{static("a b", true)}, wantBody: "mtenant: invalid id\n"},
		{name: "resolver error", resolvers: []Resolver{fail(errors.New("lookup failed"))}, wantBody: "lookup failed\n"},
		{name: "nil OnError uses default", opts: []Option{Required(true), OnError(nil)}, wantBody: "mtenant: not found\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("next should not be called")
			})
			w := httptest.NewRecorder()
			Middleware(tt.resolvers, tt.opts...)(next).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, "text/plain; charset=utf-8", w.Header().Get("Content-Type"))
			assert.Equal(t, tt.wantBody, w.Body.String())
		})
	}
}

func TestMiddlewareOnResolved(t *testing.T) {
	type extraKey struct{}

	tests := []struct {
		name       string
		resolvers  []Resolver
		wantCalled bool
	}{
		{name: "resolved", resolvers: []Resolver{static("acme", true)}, wantCalled: true},
		{name: "not resolved", resolvers: []Resolver{static("", false)}},
		{name: "invalid id", resolvers: []Resolver{static("a/b", true)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			onResolved := OnResolved(func(ctx context.Context, id string) context.Context {
				ctxID, _ := IDFromContext(ctx)
				assert.Equal(t, id, ctxID, "id should be in ctx before OnResolved")
				calls = append(calls, id)
				return context.WithValue(ctx, extraKey{}, "extra")
			})
			var extra any
			next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				extra = r.Context().Value(extraKey{})
			})
			h := Middleware(tt.resolvers, onResolved, OnError(func(http.ResponseWriter, *http.Request, error) {}))
			h(next).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

			if !tt.wantCalled {
				assert.Empty(t, calls)
				assert.Nil(t, extra)
				return
			}
			assert.Equal(t, []string{"acme"}, calls)
			assert.Equal(t, "extra", extra, "ctx returned by OnResolved should reach next")
		})
	}
}

func TestMiddlewareNilResolverPanics(t *testing.T) {
	assert.PanicsWithValue(t, "mtenant: nil resolver", func() {
		Middleware([]Resolver{Header("X-Tenant-ID"), nil})
	})
}
