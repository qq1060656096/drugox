package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 单元测试用 SQLite 代替 MySQL，不依赖外部服务
	"github.com/qq1060656096/drugox/mhttpx"
)

// 自带命令的文字在测试里固定用英语，不随运行测试的机器的语言变化；要测其他语言时用 useCLILang。
func init() { useLangEnv("") }

// useLangEnv 把决定命令行语言的环境换成固定的：DRUGOX_LANG 是 lang（空表示没设置），
// 没有保存的默认语言，也识别不出系统语言。
func useLangEnv(lang string) {
	cliLangEnv = func() clilang.Env {
		return clilang.Env{
			Getenv: func(key string) string {
				if key == clilang.EnvVar {
					return lang
				}
				return ""
			},
			ConfigPath:  func() (string, error) { return "", os.ErrNotExist },
			OSLanguages: func() []string { return nil },
		}
	}
}

// useCLILang 让本测试里自带命令的文字用 lang，测试结束时恢复成英语。改的是包级变量，不能和 t.Parallel 一起用。
func useCLILang(t *testing.T, lang string) {
	t.Helper()
	useLangEnv(lang)
	t.Cleanup(func() { useLangEnv("") })
}

// testContext 返回 30 秒后超时的 ctx，避免会阻塞的测试挂死。
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// baseConfig 返回 testdata/config.yaml 的内容：只有 app、http、log、lang 段。
// 要在 t.Chdir 之前调用。
func baseConfig(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)
	return string(b)
}

// writeConfig 把 content 写到临时目录的 config.yaml，返回配置文件和（不存在的）env 文件的路径。
func writeConfig(t *testing.T, content string) (configFile, envFile string) {
	t.Helper()
	dir := t.TempDir()
	configFile = filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(configFile, []byte(content), 0o600))
	return configFile, filepath.Join(dir, "none.env")
}

// sqliteDatabase 返回 database 段：local.default 是临时目录里的 SQLite 数据库，连接和 Ping 都不需要外部服务。
func sqliteDatabase(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("database:\n  local:\n    default: {driver: sqlite, dsn: %q}\n", filepath.Join(t.TempDir(), "app.db"))
}

// unreachableRedis 返回 redis 段：default 指向本机一个没有服务监听的端口，连接会被立即拒绝。
func unreachableRedis(t *testing.T) string {
	t.Helper()
	// 拿一个空闲端口再关掉，保证没有服务在监听
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return fmt.Sprintf("redis:\n  default: {addrs: [%q], dial_timeout: 1s}\n", addr)
}

// tlhConfig 是 languages 里有 tlh（克林贡语）的配置：语言标签合法，能通过配置校验，
// 但 go-i18n 没有它的复数规则，创建翻译器（mlang.New）时才失败。
const tlhConfig = "app: {name: x}\nlog: {level: error}\nlang: {source_language: en, default_language: en, languages: [en, tlh]}\n"

// noEnv 是什么环境变量都没有的 LookupEnv，让测试不受本机环境影响。
func noEnv(string) (string, bool) { return "", false }

// newTestApp 用基础配置加上 extra 段创建 App，测试结束时 Shutdown。
func newTestApp(t *testing.T, extra string, modules ...Module) *App {
	t.Helper()
	cfg, env := writeConfig(t, baseConfig(t)+extra)
	a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, Modules: modules, LookupEnv: noEnv})
	require.NoError(t, err)
	cleanupShutdown(t, a)
	return a
}

// cleanupShutdown 在测试结束时 Shutdown a。
func cleanupShutdown(t *testing.T, a *App) {
	t.Helper()
	t.Cleanup(func() {
		// t.Context() 在 Cleanup 之前已经取消，这里另建 ctx
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, a.Shutdown(ctx))
	})
}

// serve 用 h 处理一个请求，header 是要加的请求头。
func serve(h http.Handler, method, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// decodeProblem 检查响应是 problem JSON，并解码。
func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) mhttpx.Problem {
	t.Helper()
	require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"), rec.Body.String())
	var p mhttpx.Problem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
	return p
}

// recorder 记录模块各个钩子的调用顺序，可以并发使用。
type recorder struct {
	mu    sync.Mutex
	calls []string
}

// add 记录一次调用。
func (r *recorder) add(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

// take 返回目前的记录并清空。
func (r *recorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = nil
	return calls
}

// recordedModule 返回名为 name 的模块：Boot、Routes、Shutdown 都记录到 rec，
// Routes 注册 GET /<name>，返回模块名。bootErr 不为 nil 时 Boot 返回它。
func recordedModule(name string, rec *recorder, bootErr error) Module {
	return Module{
		Name: name,
		Boot: func(context.Context, *App) error {
			rec.add("boot " + name)
			return bootErr
		},
		Routes: func(r chi.Router, _ *App) {
			rec.add("routes " + name)
			r.Get("/"+name, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
		},
		Shutdown: func(context.Context) error {
			rec.add("shutdown " + name)
			return nil
		},
	}
}

// execute 用 modules 构造根命令并以 args 执行，返回标准输出和标准错误。
func execute(t *testing.T, ctx context.Context, modules []Module, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return executeOptions(t, ctx, Options{Modules: modules}, args...)
}

// executeOptions 用 opts 构造根命令并以 args 执行，返回标准输出和标准错误。
func executeOptions(t *testing.T, ctx context.Context, opts Options, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := Command(opts)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetContext(ctx)
	err = clilang.Execute(cliContext(), cmd) // 和 Main 一样执行，错误按命令行的语言翻译
	return out.String(), errOut.String(), err
}
