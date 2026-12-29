package mtenant

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigValidateBaseDomain(t *testing.T) {
	validate := func(domain string) error {
		return Config{Resolvers: []string{"subdomain"}, BaseDomain: domain}.Validate()
	}
	for _, domain := range []string{"localhost", "a-1.example.com", "Example.COM", ".example.com", "example.com.", "xn--fiqs8s.example"} {
		assert.NoError(t, validate(domain), domain)
	}
	for _, domain := range []string{
		"example.com:8080", "https://example.com", "*.example.com", "example.com/", "example.com/shop",
		" example.com", "example.com ", "example..com", ".", "中国.example",
	} {
		assert.EqualError(t, validate(domain), fmt.Sprintf("tenant.base_domain: mtenant: must be a plain domain such as example.com, "+
			"without scheme, port, path or wildcard, got %q", domain))
	}
	assert.NoError(t, Config{Resolvers: []string{"header"}, BaseDomain: "example.com:8080"}.Validate(), "unused without the subdomain resolver")
}

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantMsg []string
	}{
		{name: "empty", cfg: Config{}},
		{name: "header and query with defaults", cfg: Config{Resolvers: []string{"header", "query"}}},
		{
			name: "all resolvers",
			cfg: Config{
				Resolvers:  []string{"header", "subdomain", "query", "path"},
				BaseDomain: "example.com", PathSegment: 1,
			},
		},
		{name: "path segment unused", cfg: Config{Resolvers: []string{"header"}}},
		{
			name:    "unknown resolver",
			cfg:     Config{Resolvers: []string{"header", "cookie"}},
			wantMsg: []string{`tenant.resolvers[1]: mtenant: unknown resolver "cookie"`},
		},
		{
			name:    "resolver name is case sensitive",
			cfg:     Config{Resolvers: []string{"Header"}},
			wantMsg: []string{`tenant.resolvers[0]: mtenant: unknown resolver "Header"`},
		},
		{
			name:    "subdomain without base domain",
			cfg:     Config{Resolvers: []string{"subdomain"}},
			wantMsg: []string{"tenant.base_domain: mtenant: required by the subdomain resolver"},
		},
		{
			name:    "path segment zero",
			cfg:     Config{Resolvers: []string{"path"}},
			wantMsg: []string{"tenant.path_segment: mtenant: must be >= 1 for the path resolver, got 0"},
		},
		{
			name:    "path segment negative",
			cfg:     Config{Resolvers: []string{"path"}, PathSegment: -1},
			wantMsg: []string{"got -1"},
		},
		{
			name: "all errors reported",
			cfg:  Config{Resolvers: []string{"subdomain", "path", "cookie"}},
			wantMsg: []string{
				"tenant.base_domain: mtenant: required",
				"tenant.path_segment: mtenant: must be >= 1",
				`tenant.resolvers[2]: mtenant: unknown resolver "cookie"`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			rs, fromErr := FromConfig(tt.cfg)
			if len(tt.wantMsg) == 0 {
				require.NoError(t, err)
				require.NoError(t, fromErr)
				assert.Len(t, rs, len(tt.cfg.Resolvers))
				return
			}
			require.Error(t, err)
			for _, msg := range tt.wantMsg {
				assert.ErrorContains(t, err, msg)
			}
			assert.Nil(t, rs)
			assert.Equal(t, err, fromErr)
		})
	}
}

func TestFromConfig(t *testing.T) {
	tests := []struct {
		name   string
		cfg    Config
		header http.Header
		target string
		want   []string // 每个识别方式按顺序识别出的 ID
	}{
		{
			name: "order and defaults",
			cfg: Config{
				Resolvers:  []string{"query", "header", "path", "subdomain"},
				BaseDomain: "example.com", PathSegment: 2,
			},
			header: http.Header{"X-Tenant-Id": {"h"}},
			target: "http://s.example.com/v1/p?x-tenant-id=q",
			want:   []string{"q", "h", "p", "s"},
		},
		{
			name:   "custom names",
			cfg:    Config{Resolvers: []string{"header", "query"}, Header: "X-Org", QueryParam: "org"},
			header: http.Header{"X-Org": {"h"}, "X-Tenant-Id": {"default"}},
			target: "/?org=q&x-tenant-id=default",
			want:   []string{"h", "q"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs, err := FromConfig(tt.cfg)
			require.NoError(t, err)

			r := httptest.NewRequest(http.MethodGet, tt.target, nil)
			for k, v := range tt.header {
				r.Header[k] = v
			}
			got := make([]string, 0, len(rs))
			for _, res := range rs {
				id, ok, err := res.Resolve(r)
				require.NoError(t, err)
				require.True(t, ok)
				got = append(got, id)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestConfigDecode(t *testing.T) {
	// 模拟 mconfig 包从 YAML 解出来的 map
	raw := map[string]any{
		"resolvers":    []any{"header", "subdomain"},
		"required":     true,
		"header":       "X-Tenant-ID",
		"base_domain":  "example.com",
		"query_param":  "x-tenant-id",
		"path_segment": 1,
	}
	var cfg Config
	require.NoError(t, mapstructure.Decode(raw, &cfg))

	want := Config{
		Resolvers:   []string{"header", "subdomain"},
		Required:    true,
		Header:      "X-Tenant-ID",
		BaseDomain:  "example.com",
		QueryParam:  "x-tenant-id",
		PathSegment: 1,
	}
	assert.Equal(t, want, cfg)
	assert.NoError(t, cfg.Validate())
}
