package mlang

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// request 是一次测试请求里携带的语言信息，空值表示不带。
type request struct {
	query, cookie, accept string
}

// newRequest 构造带上 q 里语言信息的请求，使用默认的参数名和 cookie 名。
func newRequest(q request) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if q.query != "" {
		r.URL.RawQuery = "lang=" + q.query
	}
	if q.cookie != "" {
		r.AddCookie(&http.Cookie{Name: "lang", Value: q.cookie})
	}
	if q.accept != "" {
		r.Header.Set("Accept-Language", q.accept)
	}
	return r
}

func TestNegotiate(t *testing.T) {
	// 默认语言是 en，命中其他语言时能和默认值区分开
	base := Config{Languages: []string{"en", "zh-CN", "ja"}}
	tests := []struct {
		name string
		cfg  *Config // 为 nil 时用 base
		req  request
		want string
	}{
		{name: "nothing uses default", want: "en"},
		{name: "query", req: request{query: "zh-CN"}, want: "zh-CN"},
		{name: "cookie", req: request{cookie: "ja"}, want: "ja"},
		{name: "accept language", req: request{accept: "ja,en;q=0.5"}, want: "ja"},
		{name: "accept language closest match", req: request{accept: "zh-Hans-CN;q=0.9,en;q=0.8"}, want: "zh-CN"},
		{name: "accept language skips unsupported", req: request{accept: "fr;q=0.9,ja;q=0.8"}, want: "ja"},
		{name: "accept language unsupported", req: request{accept: "fr,de;q=0.9"}, want: "en"},
		{name: "accept language wildcard", req: request{accept: "fr;q=0.9,*;q=0.1"}, want: "en"},
		{name: "accept language invalid", req: request{accept: "a;q=x;;"}, want: "en"},
		{name: "query is case insensitive", req: request{query: "ZH-cn"}, want: "zh-CN"},
		{name: "query with underscore", req: request{query: "zh_CN"}, want: "zh-CN"},
		{name: "query unsupported", req: request{query: "fr"}, want: "en"},
		{name: "query needs exact language", req: request{query: "zh"}, want: "en"},
		{name: "query invalid", req: request{query: "not-a-language!"}, want: "en"},
		{name: "cookie unsupported", req: request{cookie: "fr"}, want: "en"},
		{
			name: "query first",
			req:  request{query: "ja", cookie: "zh-CN", accept: "zh-CN"},
			want: "ja",
		},
		{name: "cookie before accept language", req: request{cookie: "zh-CN", accept: "ja"}, want: "zh-CN"},
		{name: "unsupported falls through", req: request{query: "fr", cookie: "de", accept: "ja"}, want: "ja"},
		{
			name: "configured order",
			cfg:  &Config{Languages: []string{"en", "zh-CN", "ja"}, Negotiation: []string{"accept_language", "query"}},
			req:  request{query: "ja", accept: "zh-CN"},
			want: "zh-CN",
		},
		{
			name: "unconfigured method not used",
			cfg:  &Config{Languages: []string{"en", "zh-CN", "ja"}, Negotiation: []string{"cookie"}},
			req:  request{query: "ja", accept: "ja"},
			want: "en",
		},
		{
			name: "configured default",
			cfg:  &Config{DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}},
			req:  request{query: "fr", accept: "fr"},
			want: "zh-CN",
		},
		{
			name: "canonical language returned",
			cfg:  &Config{DefaultLanguage: "zh_cn", Languages: []string{"en", "zh_cn"}},
			req:  request{query: "zh-CN"},
			want: "zh-CN",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base
			if tt.cfg != nil {
				cfg = *tt.cfg
			}
			tr := newTranslator(t, cfg)
			assert.Equal(t, tt.want, tr.Negotiate(newRequest(tt.req)))
		})
	}
}

// TestNegotiateIgnoresCustomHeader 验证请求头只认标准的 Accept-Language：X-Language 这样的自定义请求头不参与协商。
func TestNegotiateIgnoresCustomHeader(t *testing.T) {
	tr := newTranslator(t, Config{Languages: []string{"en", "zh-CN", "ja"}})
	r := newRequest(request{})
	r.Header.Set("X-Language", "ja")
	assert.Equal(t, "en", tr.Negotiate(r), "a custom header does not choose the language")

	r.Header.Set("Accept-Language", "zh-CN")
	assert.Equal(t, "zh-CN", tr.Negotiate(r))
}

// TestNegotiateUnknownMethod 验证未知的协商方式不确定语言（配置校验会拒绝它，这里直接调用内部方法）。
func TestNegotiateUnknownMethod(t *testing.T) {
	tr := newTranslator(t, Config{Languages: []string{"en", "ja"}})
	lang, ok := tr.negotiate("unknown", newRequest(request{query: "ja", cookie: "ja", accept: "ja"}))
	assert.False(t, ok)
	assert.Empty(t, lang)
}

func TestNegotiateCustomNames(t *testing.T) {
	tr := newTranslator(t, Config{
		Languages:  []string{"en", "zh-CN", "ja"},
		QueryParam: "locale", Cookie: "locale",
	})
	tests := []struct {
		name string
		req  func(r *http.Request)
		want string
	}{
		{name: "query", req: func(r *http.Request) { r.URL.RawQuery = "locale=ja" }, want: "ja"},
		{name: "cookie", req: func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "locale", Value: "ja"}) }, want: "ja"},
		{
			name: "default names not used",
			req: func(r *http.Request) {
				r.URL.RawQuery = "lang=ja"
				r.AddCookie(&http.Cookie{Name: "lang", Value: "ja"})
			},
			want: "en",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			tt.req(r)
			assert.Equal(t, tt.want, tr.Negotiate(r))
		})
	}
}

func TestMiddleware(t *testing.T) {
	tr := newTranslator(t, testConfig, os.DirFS("testdata"))
	tests := []struct {
		name     string
		req      request
		wantLang string
		wantT    string
	}{
		{name: "negotiated", req: request{query: "en"}, wantLang: "en", wantT: "Save"},
		{name: "accept language", req: request{accept: "zh-Hans-CN;q=0.9,en;q=0.8"}, wantLang: "zh-CN", wantT: "保存"},
		{name: "default", wantLang: "zh-CN", wantT: "保存"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var called bool
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				ctx := r.Context()
				lang, ok := LanguageFromContext(ctx)
				assert.True(t, ok)
				assert.Equal(t, tt.wantLang, lang)
				got, ok := FromContext(ctx)
				assert.True(t, ok)
				assert.Same(t, tr, got)
				assert.Equal(t, tt.wantT, T(ctx, "Save"))
				w.WriteHeader(http.StatusNoContent)
			})
			rec := httptest.NewRecorder()
			tr.Middleware(next).ServeHTTP(rec, newRequest(tt.req))

			require.True(t, called)
			assert.Equal(t, http.StatusNoContent, rec.Code)
			assert.Equal(t, tt.wantLang, rec.Header().Get("Content-Language"))
		})
	}
}

func TestMiddlewareVary(t *testing.T) {
	langs := []string{"en", "zh-CN"}
	tests := []struct {
		name     string
		cfg      Config
		existing []string // 外层已经设置的 Vary
		want     []string // 为 nil 表示没有 Vary
	}{
		{
			name: "default negotiation",
			cfg:  Config{Languages: langs},
			want: []string{"Cookie", "Accept-Language"},
		},
		{
			name: "query only",
			cfg:  Config{Languages: langs, Negotiation: []string{"query"}},
		},
		{
			name: "configured order without query",
			cfg:  Config{Languages: langs, Negotiation: []string{"accept_language", "query", "cookie"}},
			want: []string{"Accept-Language", "Cookie"},
		},
		{
			name: "duplicate method listed once",
			cfg:  Config{Languages: langs, Negotiation: []string{"accept_language", "accept_language"}},
			want: []string{"Accept-Language"},
		},
		{
			name:     "existing values kept and not repeated",
			cfg:      Config{Languages: langs},
			existing: []string{"Accept-Encoding, accept-language"},
			want:     []string{"Accept-Encoding, accept-language", "Cookie"},
		},
		{
			name:     "wildcard left alone",
			cfg:      Config{Languages: langs},
			existing: []string{"*"},
			want:     []string{"*"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTranslator(t, tt.cfg)
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			rec := httptest.NewRecorder()
			for _, v := range tt.existing {
				rec.Header().Add("Vary", v)
			}
			tr.Middleware(next).ServeHTTP(rec, newRequest(request{}))

			assert.Equal(t, tt.want, rec.Header().Values("Vary"))
		})
	}
}
