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

// tenantKey 是测试里模拟鉴权中间件放进 ctx 的身份 key。
type tenantKey struct{}

// hosts 是测试用的自定义域名表。
var hosts = map[string]string{"shop.acme.com": "acme"}

func TestResolvers(t *testing.T) {
	credential := Credential(func(r *http.Request) (string, bool) {
		id, ok := r.Context().Value(tenantKey{}).(string)
		return id, ok
	})
	host := Host(func(h string) (string, bool) {
		id, ok := hosts[h]
		return id, ok
	})
	errBoom := errors.New("boom")

	tests := []struct {
		name     string
		resolver Resolver
		target   string
		header   http.Header
		tenant   string // 非空时模拟鉴权中间件放进 ctx 的租户
		wantID   string
		wantOK   bool
		wantErr  error
	}{
		{
			name: "header hit", resolver: Header("X-Tenant-ID"),
			target: "/", header: http.Header{"X-Tenant-Id": {"acme"}},
			wantID: "acme", wantOK: true,
		},
		{
			name: "header name case insensitive", resolver: Header("x-tenant-id"),
			target: "/", header: http.Header{"X-Tenant-Id": {"acme"}},
			wantID: "acme", wantOK: true,
		},
		{name: "header missing", resolver: Header("X-Tenant-ID"), target: "/"},
		{
			name: "header empty", resolver: Header("X-Tenant-ID"),
			target: "/", header: http.Header{"X-Tenant-Id": {""}},
		},

		{
			name: "subdomain hit", resolver: Subdomain("example.com"),
			target: "http://acme.example.com/", wantID: "acme", wantOK: true,
		},
		{
			name: "subdomain with port", resolver: Subdomain("example.com"),
			target: "http://acme.example.com:8080/", wantID: "acme", wantOK: true,
		},
		{
			name: "subdomain multi level takes nearest", resolver: Subdomain("example.com"),
			target: "http://www.acme.example.com/", wantID: "acme", wantOK: true,
		},
		{
			name: "subdomain case insensitive", resolver: Subdomain("Example.COM"),
			target: "http://ACME.example.Com:8080/", wantID: "acme", wantOK: true,
		},
		{
			name: "subdomain trailing dots", resolver: Subdomain(".example.com."),
			target: "http://acme.example.com./", wantID: "acme", wantOK: true,
		},
		{name: "subdomain base domain itself", resolver: Subdomain("example.com"), target: "http://example.com/"},
		{name: "subdomain other domain", resolver: Subdomain("example.com"), target: "http://acme.other.com/"},
		{name: "subdomain suffix not on label boundary", resolver: Subdomain("example.com"), target: "http://acmeexample.com/"},
		{name: "subdomain empty base domain", resolver: Subdomain(""), target: "http://acme.example.com/"},

		{name: "query hit", resolver: Query("tenant"), target: "/orders?tenant=acme", wantID: "acme", wantOK: true},
		{name: "query missing", resolver: Query("tenant"), target: "/orders?t=acme"},
		{name: "query empty", resolver: Query("tenant"), target: "/orders?tenant="},

		{name: "path first segment", resolver: PathSegment(1), target: "/acme/orders", wantID: "acme", wantOK: true},
		{name: "path second segment", resolver: PathSegment(2), target: "/v1/acme/orders", wantID: "acme", wantOK: true},
		{name: "path trailing slash", resolver: PathSegment(1), target: "/acme/", wantID: "acme", wantOK: true},
		{name: "path root", resolver: PathSegment(1), target: "/"},
		{name: "path too short", resolver: PathSegment(3), target: "/acme/orders"},
		{name: "path empty segment", resolver: PathSegment(2), target: "/acme//orders"},
		{name: "path index zero", resolver: PathSegment(0), target: "/acme/orders"},

		{name: "host hit", resolver: host, target: "http://shop.acme.com/", wantID: "acme", wantOK: true},
		{
			name: "host normalized before lookup", resolver: host,
			target: "http://Shop.ACME.com.:8443/", wantID: "acme", wantOK: true,
		},
		{name: "host miss", resolver: host, target: "http://shop.globex.com/"},

		{name: "credential hit", resolver: credential, target: "/", tenant: "acme", wantID: "acme", wantOK: true},
		{name: "credential miss", resolver: credential, target: "/"},

		{
			name: "resolver func error",
			resolver: ResolverFunc(func(*http.Request) (string, bool, error) {
				return "", false, errBoom
			}),
			target: "/", wantErr: errBoom,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tt.target, nil)
			for k, v := range tt.header {
				r.Header[k] = v
			}
			if tt.tenant != "" {
				r = r.WithContext(context.WithValue(r.Context(), tenantKey{}, tt.tenant))
			}
			id, ok, err := tt.resolver.Resolve(r)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOK, ok)
			if tt.wantOK {
				assert.Equal(t, tt.wantID, id)
			}
		})
	}
}

func TestResolverNilFuncPanics(t *testing.T) {
	assert.PanicsWithValue(t, "mtenant: nil host lookup", func() { Host(nil) })
	assert.PanicsWithValue(t, "mtenant: nil credential func", func() { Credential(nil) })
}
