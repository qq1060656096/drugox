package app

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mcache/memory"
	"github.com/qq1060656096/drugox/mdb"
	mdbsqlite "github.com/qq1060656096/drugox/mdb/sqlite"
	"github.com/qq1060656096/drugox/mlog"
)

func TestLifecycleOrder(t *testing.T) {
	rec := &recorder{}
	a := newTestApp(t, "",
		recordedModule("first", rec, nil),
		Module{Name: "plain"}, // 什么钩子都没有
		recordedModule("second", rec, nil),
	)

	require.NoError(t, a.Boot(t.Context()))
	assert.Equal(t, []string{"boot first", "boot second", "routes first", "routes second"}, rec.take())
	for _, path := range []string{"/first", "/second"} {
		assert.Equal(t, http.StatusOK, serve(a.Handler(), http.MethodGet, path, nil).Code, path)
	}
	assert.Error(t, a.Boot(t.Context()), "boot twice")

	require.NoError(t, a.Shutdown(t.Context()))
	assert.Equal(t, []string{"shutdown second", "shutdown first"}, rec.take())
	require.NoError(t, a.Shutdown(t.Context()), "shutdown twice")
	assert.Empty(t, rec.take(), "modules are shut down only once")
}

func TestBootFailure(t *testing.T) {
	rec := &recorder{}
	boom := errors.New("boom")
	a := newTestApp(t, "",
		recordedModule("first", rec, nil),
		recordedModule("second", rec, boom),
		recordedModule("third", rec, nil),
	)

	err := a.Boot(t.Context())
	require.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), "boot module second")
	assert.Equal(t, []string{"boot first", "boot second"}, rec.take(), "no routes after a failed boot")

	require.NoError(t, a.Shutdown(t.Context()))
	assert.Equal(t, []string{"shutdown first"}, rec.take(), "only successfully booted modules are shut down")
}

func TestShutdownErrors(t *testing.T) {
	errA, errB := errors.New("a failed"), errors.New("b failed")
	shutdown := func(err error) func(context.Context) error {
		return func(context.Context) error { return err }
	}
	cfg, env := writeConfig(t, baseConfig(t))
	a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{
		{Name: "a", Shutdown: shutdown(errA)},
		{Name: "b", Shutdown: shutdown(errB)},
	}})
	require.NoError(t, err)
	require.NoError(t, a.Boot(t.Context()))

	err = a.Shutdown(t.Context())
	assert.ErrorIs(t, err, errA)
	assert.ErrorIs(t, err, errB)
	assert.Equal(t, err, a.Shutdown(t.Context()), "later calls return the first result")
}

// TestShutdownCloseErrors 检查 Shutdown 关闭组件时，某个组件出错不影响关闭其他组件，
// 错误带上组件名，按关闭顺序 cache → redis → database → log 汇总返回。
func TestShutdownCloseErrors(t *testing.T) {
	content := "app: {name: testapp, env: test}\n" +
		"log:\n  outputs:\n    - driver: " + closeErrDriver + "\n" +
		fmt.Sprintf("database:\n  local:\n    default: {driver: %s, dsn: %q}\n", closeErrDriver, filepath.Join(t.TempDir(), "app.db")) +
		unreachableRedis(t) +
		"cache:\n  bins:\n    default: {driver: " + closeErrDriver + "}\n"
	cfg, env := writeConfig(t, content)
	a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv})
	require.NoError(t, err)
	// 先关掉 redis 客户端，Shutdown 再关闭时返回 redis.ErrClosed
	require.NoError(t, a.Redis.MustClient("default").Close())

	err = a.Shutdown(t.Context())
	for _, want := range []error{errCloseCache, redis.ErrClosed, errCloseDatabase, errCloseLog} {
		assert.ErrorIs(t, err, want)
	}
	assert.Regexp(t, `(?s)^app: close cache: .*\napp: close redis: .*\napp: close database: .*\napp: close log: `, err.Error())
}

func TestRun(t *testing.T) {
	a := newTestApp(t, "", recordedModule("hello", &recorder{}, nil))
	require.NoError(t, a.Boot(t.Context()))

	ctx, cancel := context.WithCancel(testContext(t))
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()

	addr := waitListening(t, a)
	resp, err := http.Get("http://" + addr + "/hello")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err, "run returns nil after ctx is canceled")
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after ctx was canceled")
	}

	// Run 返回后服务器还在，Shutdown 之后才关闭
	resp, err = http.Get("http://" + addr + "/healthz")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.NoError(t, a.Shutdown(testContext(t)))
	_, err = http.Get("http://" + addr + "/healthz")
	assert.Error(t, err, "server is closed after shutdown")
	assert.Error(t, a.Run(testContext(t)), "run after shutdown")
}

func TestRunCanceledContext(t *testing.T) {
	a := newTestApp(t, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.NoError(t, a.Run(ctx), "ctx canceled before run")
}

// TestShutdownReleasesPort 检查 Shutdown 返回时端口已经释放，可以马上重新监听：
// ctx 已取消时 Run 立刻返回，Serve 可能还没开始，Shutdown 也要关掉监听。
func TestShutdownReleasesPort(t *testing.T) {
	for i := range 50 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		addr := ln.Addr().String()
		require.NoError(t, ln.Close())

		a := newTestApp(t, "")
		a.http.Addr = addr
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.NoError(t, a.Run(ctx))
		require.NoError(t, a.Shutdown(testContext(t)))

		ln, err = net.Listen("tcp", addr)
		require.NoError(t, err, "round %d: listen again right after shutdown", i)
		require.NoError(t, ln.Close())
	}
}

func TestRunListenError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	a := newTestApp(t, "")
	a.http.Addr = ln.Addr().String() // 端口已被占用
	err = a.Run(testContext(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "app: listen")
}

func TestBootPing(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel() // 启动途中收到了信号

	tests := []struct {
		name  string
		extra string
		ctx   context.Context // 为 nil 时用 testContext
		is    error
		want  string // 为空表示 Boot 成功
	}{
		{name: "database reachable", extra: sqliteDatabase(t)},
		{name: "database ping canceled", extra: sqliteDatabase(t), ctx: canceled, is: context.Canceled, want: "app: ping database"},
		{name: "redis ping canceled", extra: unreachableRedis(t), ctx: canceled, is: context.Canceled, want: "app: ping redis"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &recorder{}
			a := newTestApp(t, tt.extra, recordedModule("hello", rec, nil))
			ctx := tt.ctx
			if ctx == nil {
				ctx = testContext(t)
			}

			err := a.Boot(ctx)
			if tt.want == "" {
				require.NoError(t, err)
				assert.Equal(t, []string{"boot hello", "routes hello"}, rec.take())
				return
			}
			require.ErrorContains(t, err, tt.want)
			if tt.is != nil {
				assert.ErrorIs(t, err, tt.is)
			}
			assert.Empty(t, rec.take(), "modules are not booted when a ping fails")
		})
	}
}

func TestRunServeError(t *testing.T) {
	a := newTestApp(t, "")
	ctx := testContext(t)
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	waitListening(t, a)

	// 绕过 Shutdown 直接关闭监听，Serve 返回的就不是 http.ErrServerClosed
	a.mu.Lock()
	ln := a.listener
	a.mu.Unlock()
	require.NoError(t, ln.Close())

	err := receive(t, done, "run")
	require.ErrorIs(t, err, net.ErrClosed)
	assert.ErrorContains(t, err, "app: serve")
}

func TestShutdownTimeout(t *testing.T) {
	rec := &recorder{}
	started, release := make(chan struct{}), make(chan struct{})
	slow := Module{
		Name: "slow",
		Routes: func(r chi.Router, _ *App) {
			r.Get("/slow", func(http.ResponseWriter, *http.Request) {
				close(started)
				<-release
			})
		},
		Shutdown: func(context.Context) error {
			rec.add("shutdown slow")
			return nil
		},
	}
	cfg, env := writeConfig(t, baseConfig(t))
	a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{slow}})
	require.NoError(t, err)
	// 测试中途失败时兜底关闭；Shutdown 只执行一次，正常流程里这里什么也不做
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	t.Cleanup(func() { close(release) }) // 先于上面的 Shutdown 执行，让处理函数返回
	require.NoError(t, a.Boot(t.Context()))

	ctx := testContext(t)
	runErr := make(chan error, 1)
	go func() { runErr <- a.Run(ctx) }()
	addr := waitListening(t, a)

	reqErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/slow")
		if err == nil {
			_ = resp.Body.Close()
		}
		reqErr <- err
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("request did not reach the handler")
	}

	// 等待时间已经用完，还有请求在处理：优雅关闭失败，强制关闭连接
	sctx, scancel := context.WithCancel(context.Background())
	scancel()
	err = a.Shutdown(sctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "app: shutdown http server")
	assert.Equal(t, []string{"shutdown slow"}, rec.take(), "modules are shut down even if the http server is not")

	assert.Error(t, receive(t, reqErr, "request"), "in-flight request is cut off")
	assert.NoError(t, receive(t, runErr, "run"), "run returns nil once the server is closed")
}

// receive 等 what 结束并返回它的错误，10 秒内没有结束时测试失败。
func receive(t *testing.T, ch <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", what)
		return nil
	}
}

// waitListening 等 a.Run 开始监听，返回监听地址。
func waitListening(t *testing.T, a *App) string {
	t.Helper()
	var addr string
	require.Eventually(t, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.listener == nil {
			return false
		}
		addr = a.listener.Addr().String()
		return true
	}, 10*time.Second, 10*time.Millisecond)
	return addr
}

// closeErrDriver 是 TestShutdownCloseErrors 用的测试驱动名：cache、database、log 各注册一个，关闭时都返回错误。
const closeErrDriver = "test_close_error"

// 各测试驱动关闭时返回的错误。
var (
	errCloseCache    = errors.New("cache store close failed")
	errCloseDatabase = errors.New("database connector close failed")
	errCloseLog      = errors.New("log output close failed")
)

func init() {
	mcache.Register(closeErrDriver, func(map[string]any, mcache.Env) (mcache.Store, error) {
		return closeErrStore{memory.New(0)}, nil
	})
	mdb.Register(closeErrDriver, closeErrDB{})
	mlog.Register(closeErrDriver, func(mlog.OutputConfig, *slog.HandlerOptions) (slog.Handler, io.Closer, error) {
		return slog.DiscardHandler, closeErrLog{}, nil
	})
}

// closeErrStore 是 memory 缓存，Close 返回 errCloseCache。
type closeErrStore struct {
	*memory.Store
}

func (closeErrStore) Close() error { return errCloseCache }

// closeErrLog 是日志输出的 closer，Close 返回 errCloseLog。
type closeErrLog struct{}

func (closeErrLog) Close() error { return errCloseLog }

// closeErrDB 是用 SQLite 的数据库驱动，连接池关闭时 connector 返回 errCloseDatabase。
type closeErrDB struct {
	mdbsqlite.Driver
}

func (closeErrDB) Dialector(_ context.Context, dsn string) gorm.Dialector {
	return &gormsqlite.Dialector{Conn: sql.OpenDB(closeErrConnector{dsn: dsn})}
}

// closeErrConnector 用 database/sql 里注册的 SQLite 驱动建立连接。sql.DB 关闭时会调用它的 Close，返回 errCloseDatabase。
type closeErrConnector struct {
	dsn string
}

func (c closeErrConnector) Connect(context.Context) (driver.Conn, error) {
	return c.Driver().Open(c.dsn)
}

func (closeErrConnector) Driver() driver.Driver {
	db, _ := sql.Open(gormsqlite.DriverName, "") // 只为取出注册的驱动，不建立连接
	defer db.Close()
	return db.Driver()
}

func (closeErrConnector) Close() error { return errCloseDatabase }
