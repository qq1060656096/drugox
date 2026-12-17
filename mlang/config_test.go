package mlang

import (
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantMsg []string
	}{
		{name: "empty uses defaults", cfg: Config{}},
		{
			name: "full",
			cfg: Config{
				SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"},
				Negotiation: []string{"accept_language", "header", "cookie", "query"},
				QueryParam:  "locale", Cookie: "locale", Header: "X-Locale",
			},
		},
		{name: "default only", cfg: Config{DefaultLanguage: "zh-CN"}},
		{
			name: "tags compared after parsing",
			cfg:  Config{DefaultLanguage: "zh_cn", Languages: []string{"en", "zh-CN"}},
		},
		{
			name:    "default not in languages",
			cfg:     Config{Languages: []string{"zh-CN"}},
			wantMsg: []string{`lang.default_language: mlang: "en" is not in languages`},
		},
		{
			name:    "invalid source language",
			cfg:     Config{SourceLanguage: "english", DefaultLanguage: "en"},
			wantMsg: []string{`lang.source_language: mlang: invalid language "english": language:`},
		},
		{
			name:    "invalid default language",
			cfg:     Config{DefaultLanguage: "xx", Languages: []string{"en"}},
			wantMsg: []string{`lang.default_language: mlang: invalid language "xx": language:`},
		},
		{
			name:    "invalid language",
			cfg:     Config{Languages: []string{"en", "zh CN"}},
			wantMsg: []string{`lang.languages[1]: mlang: invalid language "zh CN": language:`},
		},
		{
			name:    "unknown negotiation",
			cfg:     Config{Negotiation: []string{"query", "session"}},
			wantMsg: []string{`lang.negotiation[1]: mlang: unknown method "session"`},
		},
		{
			name:    "negotiation is case sensitive",
			cfg:     Config{Negotiation: []string{"Query"}},
			wantMsg: []string{`lang.negotiation[0]: mlang: unknown method "Query"`},
		},
		{
			name: "all errors reported",
			cfg: Config{
				SourceLanguage: "?", Languages: []string{"zh-CN", "!"},
				Negotiation: []string{"url"},
			},
			wantMsg: []string{
				`lang.source_language: mlang: invalid language "?"`,
				`lang.default_language: mlang: invalid language "?"`,
				`lang.languages[1]: mlang: invalid language "!"`,
				`lang.negotiation[0]: mlang: unknown method "url"`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			tr, newErr := New(tt.cfg)
			if len(tt.wantMsg) == 0 {
				require.NoError(t, err)
				require.NoError(t, newErr)
				assert.NotNil(t, tr)
				return
			}
			require.Error(t, err)
			for _, msg := range tt.wantMsg {
				assert.ErrorContains(t, err, msg)
			}
			assert.Nil(t, tr)
			assert.Equal(t, err, newErr)
		})
	}
}

func TestConfigWithDefaults(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want Config
	}{
		{
			name: "empty",
			cfg:  Config{},
			want: Config{
				SourceLanguage: "en", DefaultLanguage: "en", Languages: []string{"en"},
				Negotiation: []string{"query", "cookie", "header", "accept_language"},
				QueryParam:  "lang", Cookie: "lang", Header: "X-Language",
			},
		},
		{
			name: "default follows source",
			cfg:  Config{SourceLanguage: "zh-CN"},
			want: Config{
				SourceLanguage: "zh-CN", DefaultLanguage: "zh-CN", Languages: []string{"zh-CN"},
				Negotiation: []string{"query", "cookie", "header", "accept_language"},
				QueryParam:  "lang", Cookie: "lang", Header: "X-Language",
			},
		},
		{
			name: "set values kept",
			cfg: Config{
				SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"zh-CN", "en"},
				Negotiation: []string{"header"}, QueryParam: "l", Cookie: "c", Header: "X-L",
			},
			want: Config{
				SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"zh-CN", "en"},
				Negotiation: []string{"header"}, QueryParam: "l", Cookie: "c", Header: "X-L",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := tt.cfg
			assert.Equal(t, tt.want, tt.cfg.withDefaults())
			assert.Equal(t, orig, tt.cfg, "withDefaults must not modify the receiver")
		})
	}
}

func TestConfigDecode(t *testing.T) {
	// 模拟 mconfig 包从 YAML 解出来的 map
	raw := map[string]any{
		"source_language":  "en",
		"default_language": "zh-CN",
		"languages":        []any{"en", "zh-CN"},
		"negotiation":      []any{"query", "cookie", "header", "accept_language"},
		"query_param":      "lang",
		"cookie":           "lang",
		"header":           "X-Language",
	}
	var cfg Config
	require.NoError(t, mapstructure.Decode(raw, &cfg))

	want := Config{
		SourceLanguage:  "en",
		DefaultLanguage: "zh-CN",
		Languages:       []string{"en", "zh-CN"},
		Negotiation:     []string{"query", "cookie", "header", "accept_language"},
		QueryParam:      "lang",
		Cookie:          "lang",
		Header:          "X-Language",
	}
	assert.Equal(t, want, cfg)
	assert.NoError(t, cfg.Validate())
}
