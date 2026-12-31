package oauth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tenanttest "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mlog"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
)

// 测试用的签名密钥：一个 31 个字节，差一个不够；一个正好 32 个字节。
const (
	secret31 = "0123456789abcdef0123456789abcde"
	secret32 = "0123456789abcdef0123456789abcdef"
)

// source 把 oauth 段的三项写成一份配置文件放进临时目录，再读成配置源。时长原样写进文件，可以写成 1h、0s 或 0。
func source(t *testing.T, secret, accessTTL, refreshTTL string) *mconfig.Source {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("oauth:\n  signing_secret: %q\n  access_ttl: %s\n  refresh_ttl: %s\n", secret, accessTTL, refreshTTL)
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
	src, err := mconfig.Load(file)
	require.NoError(t, err)
	return src
}

// TestConfigValidate 检查配置的检查：密钥不到 32 个字节、两个时长不大于 0 都不行，有问题的项一次都列出来，
// 错误里说清楚是哪一项，没有密钥的值。
func TestConfigValidate(t *testing.T) {
	require.NoError(t, Config{SigningSecret: secret32, AccessTTL: 1, RefreshTTL: 1}.Validate())

	err := Config{SigningSecret: secret31, AccessTTL: 0, RefreshTTL: -1, MaxConcurrentAuth: -1}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "oauth.signing_secret")
	assert.Contains(t, err.Error(), "oauth.access_ttl")
	assert.Contains(t, err.Error(), "oauth.refresh_ttl")
	assert.Contains(t, err.Error(), "oauth.max_concurrent_auth")
	assert.NotContains(t, err.Error(), secret31, "the secret is not in the error")

	err = Config{}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "oauth.signing_secret")
}

// TestBootInvalidConfig 检查配置不对时模块启动失败，错误里说清楚是哪一项，没有密钥的值。
// 配置在用数据库之前检查，所以不连库。
func TestBootInvalidConfig(t *testing.T) {
	for _, tt := range []struct {
		name       string
		secret     string
		accessTTL  string
		refreshTTL string
		want       string // 错误里要说到的那一项配置
	}{
		{"secret of 31 bytes", secret31, "1h", "720h", "oauth.signing_secret"},
		{"empty secret", "", "1h", "720h", "oauth.signing_secret"},
		{"access_ttl is 0s", secret32, "0s", "720h", "oauth.access_ttl"},
		{"access_ttl is 0", secret32, "0", "720h", "oauth.access_ttl"},
		{"access_ttl is negative", secret32, "-1h", "720h", "oauth.access_ttl"},
		{"refresh_ttl is 0s", secret32, "1h", "0s", "oauth.refresh_ttl"},
		{"access_ttl is not a duration", secret32, "soon", "720h", "oauth.access_ttl"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &app.App{Config: source(t, tt.secret, tt.accessTTL, tt.refreshTTL)}
			err := Module().Boot(t.Context(), a)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			if tt.secret != "" {
				assert.NotContains(t, err.Error(), tt.secret, "the secret is not in the error")
			}
		})
	}
}

// TestBootExampleSecret 检查 app.env 是 prod、签名密钥还是 .env.example 里那个时起不来：错误里说清楚要换哪个环境变量，
// 没有密钥的值。换了密钥，或者不是 prod，就不拦；这里没配数据库，所以走到后面报的是没有数据库。
func TestBootExampleSecret(t *testing.T) {
	const noDatabase = "database must be configured"
	for _, tt := range []struct {
		name, env, secret, want string
	}{
		{"prod with the example secret", app.EnvProd, exampleSigningSecret, "OAUTH_SIGNING_SECRET"},
		{"prod with its own secret", app.EnvProd, secret32, noDatabase},
		{"dev with the example secret", app.EnvDev, exampleSigningSecret, noDatabase},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &app.App{Env: tt.env, Config: source(t, tt.secret, "1h", "720h")}
			err := Module().Boot(t.Context(), a)
			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), tt.secret, "the secret is not in the error")
			// config check 不启动应用、没有数据库：配置的问题要和启动时报得一样，配置没问题时放过
			checked := Module().CheckConfig(&app.App{Env: tt.env, Config: a.Config})
			if tt.want == noDatabase {
				require.NoError(t, checked)
				return
			}
			require.EqualError(t, checked, err.Error())
		})
	}
}

// TestExampleSecret 检查 exampleSigningSecret 就是 .env.example 里的那个：那边换了值这里没跟着改，prod 的检查就拦不住了。
// 在 drugox 仓库里那份文件叫 .env.example.tmpl；都没有（如项目把它删了）就跳过。
func TestExampleSecret(t *testing.T) {
	for _, name := range []string{".env.example", ".env.example.tmpl"} {
		content, err := os.ReadFile(filepath.Join("..", "..", "..", name))
		if os.IsNotExist(err) {
			continue
		}
		require.NoError(t, err)
		lines := strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n")
		assert.Contains(t, lines, "OAUTH_SIGNING_SECRET="+exampleSigningSecret, name)
		return
	}
	t.Skip("no .env.example")
}

// TestLoadConfig 检查三项配置都读对了。
func TestLoadConfig(t *testing.T) {
	cfg, err := loadConfig(&app.App{Config: source(t, secret32, "1h", "720h")})
	require.NoError(t, err)
	assert.Equal(t, Config{SigningSecret: secret32, AccessTTL: time.Hour, RefreshTTL: 720 * time.Hour}, cfg)
}

// TestRequireLoginInvalidConfig 检查配置不对、没配数据库时 RequireLogin 返回错误，用它的模块就启动失败。
func TestRequireLoginInvalidConfig(t *testing.T) {
	for _, tt := range []struct{ name, secret, want string }{
		{"secret of 31 bytes", secret31, "oauth.signing_secret"},
		{"no database", secret32, "database must be configured"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mw, err := RequireLogin(&app.App{Config: source(t, tt.secret, "1h", "720h")})
			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), tt.secret, "the secret is not in the error")
			assert.Nil(t, mw)
		})
	}
}

// TestModule 检查模块装得起来：用应用的默认库、配置和日志 Boot，Routes 挂上两个接口，请求能一路走到库。
// 这里没挂语言协商和请求 ID 两个中间件，所以句子是英文原文、request_id 是空的；各种情况的测试在 entry 包。
func TestModule(t *testing.T) {
	dbs, _ := idbtest.Open(t)
	logger, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{{
		Driver: "file", Format: "json", Options: map[string]any{"path": filepath.Join(t.TempDir(), "app.log")},
	}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, logger.Close()) })
	a := &app.App{DB: dbs, Log: logger, Config: source(t, secret32, "1h", "720h")}
	m := Module()
	require.NoError(t, m.Boot(t.Context(), a))
	r := chi.NewRouter()
	r.Use(tenanttest.Middleware(a.DB))
	m.Routes(r, a)

	post := func(path, form string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// 库是空的：没有这家租户，登录不了
	rec := post("/oauth/token", "grant_type=password&tenant_code=GS000001&username=13800000000&password=correct+horse+1")
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"error": "invalid_grant", "error_description": "Wrong login name or password",
		"code": "INVALID_CREDENTIALS", "request_id": ""}`, rec.Body.String())
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

	rec = post("/oauth/token", "grant_type=refresh_token&refresh_token=not-a-refresh-token")
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"error": "invalid_grant", "error_description": "Login has expired, please sign in again",
		"code": "REFRESH_TOKEN_INVALID", "request_id": ""}`, rec.Body.String())

	// 退出：不认识的 token 也是 200，没有内容
	rec = post("/oauth/revoke", "token=not-a-refresh-token")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String())
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}
