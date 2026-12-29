package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mtenant"
)

func TestRouter(t *testing.T) {
	a := newTestApp(t, "", Module{
		Name: "demo",
		Routes: func(r chi.Router, _ *App) {
			r.Get("/items", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("items")) })
			r.Put("/items", func(http.ResponseWriter, *http.Request) {})
			r.Get("/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
			r.Route("/sub", func(r chi.Router) { // 子路由继承 404/405
				r.Get("/x", func(http.ResponseWriter, *http.Request) {})
			})
		},
	})
	require.NoError(t, a.Boot(t.Context()))
	zh := map[string]string{"Accept-Language": "zh-CN"}

	tests := []struct {
		name      string
		method    string
		path      string
		header    map[string]string
		status    int
		title     string // 不为空时响应必须是 problem JSON
		allow     string
		contentLn string
	}{
		{name: "healthz", method: http.MethodGet, path: "/healthz", status: http.StatusOK},
		{name: "readyz without dependencies", method: http.MethodGet, path: "/readyz", status: http.StatusOK},
		{name: "module route", method: http.MethodGet, path: "/items", status: http.StatusOK},
		{name: "not found", method: http.MethodGet, path: "/nope", status: http.StatusNotFound, title: "Not Found", contentLn: "en"},
		{name: "not found in chinese", method: http.MethodGet, path: "/nope", header: zh, status: http.StatusNotFound, title: "未找到", contentLn: "zh-CN"},
		{name: "method not allowed", method: http.MethodDelete, path: "/items", status: http.StatusMethodNotAllowed, title: "Method Not Allowed", allow: "GET, PUT"},
		{name: "method not allowed on healthz", method: http.MethodPost, path: "/healthz", header: zh, status: http.StatusMethodNotAllowed, title: "不允许的请求方法", allow: "GET"},
		{name: "not found in subrouter", method: http.MethodGet, path: "/sub/nope", status: http.StatusNotFound, title: "Not Found"},
		{name: "method not allowed in subrouter", method: http.MethodPost, path: "/sub/x", status: http.StatusMethodNotAllowed, title: "Method Not Allowed", allow: "GET"},
		{name: "panic in chinese", method: http.MethodGet, path: "/panic", header: zh, status: http.StatusInternalServerError, title: "服务器内部错误"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(a.Handler(), tt.method, tt.path, tt.header)
			assert.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.NotEmpty(t, rec.Header().Get("X-Request-ID"))
			if tt.title != "" {
				p := decodeProblem(t, rec)
				assert.Equal(t, tt.title, p.Title)
				assert.Equal(t, tt.status, p.Status)
				assert.Equal(t, tt.path, p.Instance)
				assert.NotEmpty(t, p.RequestID)
			}
			assert.Equal(t, tt.allow, rec.Header().Get("Allow"))
			if tt.contentLn != "" {
				assert.Equal(t, tt.contentLn, rec.Header().Get("Content-Language"))
			}
		})
	}
}

func TestRouterReadiness(t *testing.T) {
	a := newTestApp(t, sqliteDatabase(t)+unreachableRedis(t))

	rec := serve(a.Handler(), http.MethodGet, "/readyz", nil)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	var body struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "fail", body.Status)
	assert.Equal(t, "ok", body.Checks["database"])
	assert.Contains(t, body.Checks["redis"], "mredis: ping default")
}

// TestRouterReadinessOnDemandDatabase 验证运行中按需打开的库故障时实例仍然就绪，配置里的库故障时不就绪。
func TestRouterReadinessOnDemandDatabase(t *testing.T) {
	a := newTestApp(t, sqliteDatabase(t))
	closePool := func(c *mdb.Connection) {
		t.Helper()
		pool, err := c.DB().DB()
		require.NoError(t, err)
		require.NoError(t, pool.Close())
	}
	shop, err := a.DB.AddConn(t.Context(), "business", "shop", mdb.ConnConfig{Driver: "sqlite", DSN: ":memory:"})
	require.NoError(t, err)
	closePool(shop)
	rec := serve(a.Handler(), http.MethodGet, "/readyz", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	closePool(a.DB.MustConn("local", "default"))
	rec = serve(a.Handler(), http.MethodGet, "/readyz", nil)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "ping local.default")
}

func TestRouterTenant(t *testing.T) {
	a := newTestApp(t, "tenant:\n  resolvers: [header]\n  required: true\n", Module{
		Name: "demo",
		Routes: func(r chi.Router, _ *App) {
			r.Get("/whoami", func(w http.ResponseWriter, r *http.Request) {
				id, _ := mtenant.ID(r.Context())
				_, _ = w.Write([]byte(id))
			})
		},
	})
	require.NoError(t, a.Boot(t.Context()))

	tests := []struct {
		name   string
		path   string
		header map[string]string
		status int
		body   string // 200 时的响应体
		detail string // 400 时 problem 的 detail
	}{
		{name: "resolved", path: "/whoami", header: map[string]string{"X-Tenant-ID": "acme"}, status: http.StatusOK, body: "acme"},
		{name: "missing", path: "/whoami", status: http.StatusBadRequest, detail: "Missing tenant"},
		{name: "missing in chinese", path: "/whoami", header: map[string]string{"Accept-Language": "zh-CN"}, status: http.StatusBadRequest, detail: "缺少租户"},
		{name: "invalid", path: "/whoami", header: map[string]string{"X-Tenant-ID": "a:b"}, status: http.StatusBadRequest, detail: "Invalid tenant ID"},
		{name: "invalid in chinese", path: "/whoami", header: map[string]string{"X-Tenant-ID": "a:b", "Accept-Language": "zh-CN"}, status: http.StatusBadRequest, detail: "租户 ID 不合法"},
		{name: "health checks need no tenant", path: "/healthz", status: http.StatusOK},
		{name: "readiness checks need no tenant", path: "/readyz", status: http.StatusOK},
		{name: "unknown routes need no tenant", path: "/nope", status: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(a.Handler(), http.MethodGet, tt.path, tt.header)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			switch tt.status {
			case http.StatusOK:
				if tt.body != "" {
					assert.Equal(t, tt.body, rec.Body.String())
				}
			case http.StatusBadRequest:
				assert.Equal(t, tt.detail, decodeProblem(t, rec).Detail)
			}
		})
	}
}

// TestNewRouterInvalidTenant 检查 newRouter 自己也校验租户配置：New 在加载配置时已经校验过，
// 这里是兜底，配置不合法时返回错误，不挂租户中间件。
func TestNewRouterInvalidTenant(t *testing.T) {
	a := newTestApp(t, "")
	err := a.newRouter(nil, &mtenant.Config{Resolvers: []string{"cookie"}})
	require.ErrorContains(t, err, `tenant.resolvers[0]: mtenant: unknown resolver "cookie"`)
	assert.Same(t, a.mux, a.Router, "modules get the plain router")
}

func TestRouterRequestTimeout(t *testing.T) {
	route := func(r chi.Router, _ *App) {
		r.Get("/deadline", func(w http.ResponseWriter, r *http.Request) {
			_, ok := r.Context().Deadline()
			_ = json.NewEncoder(w).Encode(ok)
		})
	}
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "disabled by default", content: baseConfig(t), want: "false\n"},
		{name: "enabled", content: "app: {name: x}\nhttp: {request_timeout: 5s}\nlog: {level: error}\n", want: "true\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, env := writeConfig(t, tt.content)
			a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{Name: "demo", Routes: route}}})
			require.NoError(t, err)
			cleanupShutdown(t, a)
			require.NoError(t, a.Boot(t.Context()))
			assert.Equal(t, tt.want, serve(a.Handler(), http.MethodGet, "/deadline", nil).Body.String())
		})
	}
}

// 翻译加载顺序：mhttpx → 模块 → 项目 translations/，后加载的覆盖先加载的。
func TestTranslationOrder(t *testing.T) {
	base := baseConfig(t)
	moduleFS := fstest.MapFS{"zh-CN.toml": {Data: []byte("[\"Not Found\"]\nother = \"模块：未找到\"\n")}}

	tests := []struct {
		name    string
		module  bool // 模块带翻译
		project bool // 项目有 translations/
		want    string
	}{
		{name: "framework", want: "未找到"},
		{name: "module overrides framework", module: true, want: "模块：未找到"},
		{name: "project overrides module", module: true, project: true, want: "项目：未找到"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir) // 项目 translations/ 相对于当前目录
			if tt.project {
				require.NoError(t, os.Mkdir(filepath.Join(dir, "translations"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "translations", "zh-CN.toml"),
					[]byte("[\"Not Found\"]\nother = \"项目：未找到\"\n"), 0o600))
			}
			m := Module{Name: "demo"}
			if tt.module {
				m.Translations = moduleFS
			}
			cfg, env := writeConfig(t, base)
			a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{m}})
			require.NoError(t, err)
			cleanupShutdown(t, a)

			rec := serve(a.Handler(), http.MethodGet, "/nope", map[string]string{"Accept-Language": "zh-CN"})
			assert.Equal(t, tt.want, decodeProblem(t, rec).Title)
		})
	}
}

// TestRouterErrorLog 检查 New 不改 slog 的默认 logger，处理器返回的错误（WriteError）记在应用日志的 http 通道。
func TestRouterErrorLog(t *testing.T) {
	before := slog.Default()
	logFile := filepath.Join(t.TempDir(), "app.log")
	cfg := strings.Replace(baseConfig(t), "    - driver: console\n      stream: stderr\n",
		fmt.Sprintf("    - driver: file\n      path: %q\n", logFile), 1)
	file, env := writeConfig(t, cfg)
	a, err := New(t.Context(), Options{ConfigFile: file, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{
		Name: "demo",
		Routes: func(r chi.Router, _ *App) {
			r.Get("/fail", mhttpx.Handle(func(http.ResponseWriter, *http.Request) error { return errors.New("db down") }))
		},
	}}})
	require.NoError(t, err)
	cleanupShutdown(t, a)
	assert.Same(t, before, slog.Default(), "New leaves the default logger alone")

	require.NoError(t, a.Boot(t.Context()))
	rec := serve(a.Handler(), http.MethodGet, "/fail", nil)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	b, err := os.ReadFile(logFile)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"msg":"http request failed","channel":"http"`)
}

// TestRouterTenantLog 检查识别出租户后，这次请求的每条日志都带着它，而且只带一次：
// 处理器出错的日志，和租户中间件外面记的 panic 日志、访问日志。没有租户的请求不带。
func TestRouterTenantLog(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "app.log")
	cfg := strings.Replace(baseConfig(t), "    - driver: console\n      stream: stderr\n",
		fmt.Sprintf("    - driver: file\n      path: %q\n", logFile), 1)
	cfg = strings.Replace(cfg, "level: error", "level: info", 1) // 访问日志是 Info
	file, env := writeConfig(t, cfg+"tenant:\n  resolvers: [header]\n")
	a, err := New(t.Context(), Options{ConfigFile: file, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{
		Name: "demo",
		Routes: func(r chi.Router, _ *App) {
			r.Get("/fail", mhttpx.Handle(func(http.ResponseWriter, *http.Request) error { return errors.New("db down") }))
			r.Get("/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
		},
	}}})
	require.NoError(t, err)
	cleanupShutdown(t, a)
	require.NoError(t, a.Boot(t.Context()))

	tests := []struct {
		path   string
		header map[string]string
		want   []string // 按先后顺序的日志消息
		tenant int      // 每条日志里租户字段出现的次数
	}{
		{path: "/fail", header: map[string]string{mtenant.Key: "acme"}, want: []string{"http request failed", "http request"}, tenant: 1},
		{path: "/panic", header: map[string]string{mtenant.Key: "acme"}, want: []string{"http handler panic", "http request"}, tenant: 1},
		{path: "/fail", want: []string{"http request failed", "http request"}},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s with %d tenant", tt.path, tt.tenant), func(t *testing.T) {
			require.NoError(t, os.WriteFile(logFile, nil, 0o600)) // 清空上一个用例的日志
			rec := serve(a.Handler(), http.MethodGet, tt.path, tt.header)
			require.Equal(t, http.StatusInternalServerError, rec.Code)
			b, err := os.ReadFile(logFile)
			require.NoError(t, err)
			var got []string
			for line := range strings.Lines(string(b)) {
				var record struct {
					Msg string `json:"msg"`
				}
				require.NoError(t, json.Unmarshal([]byte(line), &record), line)
				got = append(got, record.Msg)
				assert.Equal(t, tt.tenant, strings.Count(line, `"x-tenant-id":"acme"`), line)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestMiddlewares 检查 Options.Middlewares 包在自带中间件外面，按顺序执行，对所有请求生效：
// 404、405、健康检查和它自己直接响应的预检请求都经过它。
func TestMiddlewares(t *testing.T) {
	var calls []string
	record := func(name string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, name)
				assert.Empty(t, mhttpx.RequestIDFromContext(r.Context()), "runs before the built-in middlewares")
				w.Header().Set("Access-Control-Allow-Origin", "*")
				if r.Method == http.MethodOptions && name == "second" {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				next.ServeHTTP(w, r)
			})
		}
	}
	cfg, env := writeConfig(t, baseConfig(t))
	a, err := New(t.Context(), Options{
		ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv,
		Middlewares: []func(http.Handler) http.Handler{record("first"), record("second")},
		Modules: []Module{{Name: "goods", Routes: func(r chi.Router, _ *App) {
			r.Get("/goods", func(http.ResponseWriter, *http.Request) {})
			r.Get("/panic", func(http.ResponseWriter, *http.Request) { panic("boom") })
		}}},
	})
	require.NoError(t, err)
	cleanupShutdown(t, a)
	require.NoError(t, a.Boot(t.Context()))

	tests := []struct {
		method, path string
		wantStatus   int
		wantID       bool // 是否经过自带的中间件
	}{
		{http.MethodGet, "/goods", http.StatusOK, true},
		{http.MethodGet, "/healthz", http.StatusOK, true},
		{http.MethodGet, "/nope", http.StatusNotFound, true},
		{http.MethodPost, "/goods", http.StatusMethodNotAllowed, true},
		{http.MethodGet, "/panic", http.StatusInternalServerError, true},
		{http.MethodOptions, "/goods", http.StatusNoContent, false},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			calls = nil
			rec := serve(a.Handler(), tt.method, tt.path, nil)
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, []string{"first", "second"}, calls)
			assert.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"))
			assert.Equal(t, tt.wantID, rec.Header().Get("X-Request-ID") != "")
		})
	}
}
