package mdb_test

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlite"
)

func memory() mdb.ConnConfig {
	return mdb.ConnConfig{Driver: sqlite.Name, DSN: ":memory:", MaxOpenConns: 1}
}

func newManager(t *testing.T, cfg mdb.Config, opts ...mdb.Option) *mdb.Manager {
	t.Helper()
	quiet := mdb.WithLogger(slog.New(slog.DiscardHandler))
	m, err := mdb.New(t.Context(), cfg, append([]mdb.Option{quiet}, opts...)...)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	return m
}

func pool(t *testing.T, c *mdb.Connection) *sql.DB {
	t.Helper()
	p, err := c.DB().DB()
	require.NoError(t, err)
	return p
}

// TestConn 用有相同前缀或相同连接名的配置验证分组隔离和复用。
func TestConn(t *testing.T) {
	m := newManager(t, mdb.Config{
		"account":  {"master": memory()},
		"business": {"master": memory()},
		"a.b":      {"c": memory()},
	})
	first, err := m.Conn("account", "master")
	require.NoError(t, err)
	assert.Same(t, first, m.MustConn("account", "master"))
	assert.Same(t, first.DB(), m.MustConn("account", "master").DB())
	assert.NotSame(t, first.DB(), m.MustConn("business", "master").DB())
	added, err := m.AddConn(t.Context(), "a", "b.c", memory())
	require.NoError(t, err)
	assert.Same(t, added, m.MustConn("a", "b.c"))
	assert.NotSame(t, added, m.MustConn("a.b", "c"))
	assert.Equal(t, 1, pool(t, added).Stats().MaxOpenConnections)
	for _, name := range []string{"missing", ""} {
		got, err := m.Conn("account", name)
		require.ErrorIs(t, err, mdb.ErrConnNotFound)
		assert.Nil(t, got)
	}
	assert.Panics(t, func() { m.MustConn("missing", "master") })
}

func TestNewValidatesBeforeOpening(t *testing.T) {
	cfg := mdb.Config{
		"account": {"master": memory()},
		"b":       {"one": {Driver: "unregistered", DSN: "private"}, "two": {Driver: sqlite.Name}},
	}
	m, err := mdb.New(t.Context(), cfg, mdb.WithGormConfig(func(*gorm.Config) { t.Fatal("opened a pool before validating all entries") }))
	require.Nil(t, m)
	require.ErrorIs(t, err, mdb.ErrUnknownDriver)
	require.ErrorContains(t, err, "database.b.one.driver")
	require.ErrorContains(t, err, "database.b.two.dsn")
	assert.NotContains(t, err.Error(), "private")
}

// TestNewRollsBack 验证后一个连接打开失败时，前一个已打开的池会被关闭。
func TestNewRollsBack(t *testing.T) {
	bad := memory()
	bad.DSN = filepath.Join(t.TempDir(), "missing", "shop.db")
	var configs []*gorm.Config
	m, err := mdb.New(t.Context(), mdb.Config{"business": {"a": memory(), "b": bad}},
		mdb.WithLogger(slog.New(slog.DiscardHandler)),
		mdb.WithGormConfig(func(c *gorm.Config) { configs = append(configs, c) }))
	require.Nil(t, m)
	require.ErrorContains(t, err, "mdb: open business.b")
	require.Len(t, configs, 2)
	require.NotSame(t, configs[0], configs[1])
	require.EqualError(t, configs[0].ConnPool.(*sql.DB).Ping(), "sql: database is closed")
}

func TestAddConnFailureAndRetry(t *testing.T) {
	m := newManager(t, nil)
	bad := memory()
	bad.DSN = filepath.Join(t.TempDir(), "missing", "shop.db")
	c, err := m.AddConn(t.Context(), "order", "master", bad)
	require.Nil(t, c)
	require.ErrorContains(t, err, "open order.master")
	_, err = m.Conn("order", "master")
	require.ErrorIs(t, err, mdb.ErrConnNotFound)
	c, err = m.AddConn(t.Context(), "order", "master", memory())
	require.NoError(t, err)
	_, err = m.AddConn(t.Context(), "order", "master", bad)
	require.ErrorIs(t, err, mdb.ErrConnExists)
	assert.Same(t, c, m.MustConn("order", "master"))
	require.NoError(t, m.Ping(t.Context()))
}

// TestRegistrationDoesNotBlockReaders 在开池回调中暂停，检查其他池可用且新池尚不可见。
func TestRegistrationDoesNotBlockReaders(t *testing.T) {
	started, resume := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	m := newManager(t, mdb.Config{"one": {"primary": memory()}}, mdb.WithGormConfig(func(*gorm.Config) {
		if calls.Add(1) == 2 {
			close(started)
			<-resume
		}
	}))
	done := make(chan error, 1)
	go func() {
		_, err := m.AddConn(t.Context(), "two", "primary", memory())
		done <- err
	}()
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("registration returned before initialization: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out opening a pool")
	}
	read := make(chan struct{})
	go func() {
		_, err := m.Conn("two", "primary")
		assert.ErrorIs(t, err, mdb.ErrConnNotFound)
		_, err = m.Conn("one", "primary")
		assert.NoError(t, err)
		close(read)
	}()
	select {
	case <-read:
	case <-time.After(3 * time.Second):
		t.Fatal("reader blocked while opening another pool")
	}
	release()
	require.NoError(t, <-done)
	_, err := m.Conn("two", "primary")
	require.NoError(t, err)
}

func TestConcurrentRegistration(t *testing.T) {
	var opens atomic.Int32
	m := newManager(t, nil, mdb.WithGormConfig(func(*gorm.Config) { opens.Add(1) }))
	var wg sync.WaitGroup
	var results [32]error
	for i := range results {
		wg.Go(func() {
			_, results[i] = m.AddConn(t.Context(), "tenant", "shop", memory())
			_, err := m.Conn("tenant", "shop")
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	var success int
	for _, err := range results {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, mdb.ErrConnExists)
		}
	}
	assert.Equal(t, 1, success)
	assert.EqualValues(t, 1, opens.Load())
}

func TestPingClose(t *testing.T) {
	m := newManager(t, mdb.Config{"a": {"primary": memory()}, "b": {"primary": memory()}})
	first, second := m.MustConn("a", "primary"), m.MustConn("b", "primary")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := m.Ping(ctx)
	require.ErrorIs(t, err, context.Canceled)
	assert.ErrorContains(t, err, "a.primary")
	assert.ErrorContains(t, err, "b.primary")
	require.NoError(t, m.Close())
	require.NoError(t, m.Close())
	for _, c := range []*mdb.Connection{first, second} {
		require.EqualError(t, pool(t, c).Ping(), "sql: database is closed")
	}
	require.ErrorIs(t, m.Ping(t.Context()), mdb.ErrClosed)
	_, err = m.AddConn(t.Context(), "c", "primary", memory())
	require.ErrorIs(t, err, mdb.ErrClosed)
	_, err = m.Conn("a", "primary")
	require.ErrorIs(t, err, mdb.ErrClosed)
}

// TestPingConfiguredOnly 验证 Ping 只检查配置里的连接，运行中打开的池故障时不影响结果，动态替换后的池也不再检查。
func TestPingConfiguredOnly(t *testing.T) {
	m := newManager(t, mdb.Config{"business": {"b1": memory(), "b2": memory()}})
	added, err := m.AddConn(t.Context(), "business", "b3", memory())
	require.NoError(t, err)
	require.NoError(t, pool(t, added).Close())
	next := memory()
	next.MaxIdleConns = 1
	replaced, release, err := m.AcquireConn(t.Context(), "business", "b2", next)
	require.NoError(t, err)
	defer release()
	require.NoError(t, pool(t, replaced).Close())
	require.NoError(t, m.Ping(t.Context()))

	require.NoError(t, pool(t, m.MustConn("business", "b1")).Close())
	require.EqualError(t, m.Ping(t.Context()), "mdb: ping business.b1: sql: database is closed")
}

// TestPoolLookupFailure 模拟开池后插件无法再解析连接池，检查报错和关闭行为。
func TestPoolLookupFailure(t *testing.T) {
	m, err := mdb.New(t.Context(), mdb.Config{"biz": {"a": memory(), "b": memory()}})
	require.NoError(t, err)
	a := m.MustConn("biz", "a")
	first, second := pool(t, a), pool(t, m.MustConn("biz", "b"))
	defer first.Close()
	defer second.Close()
	a.DB().Statement.ConnPool = brokenConnector{first}

	err = m.Ping(t.Context())
	require.ErrorIs(t, err, assert.AnError)
	assert.ErrorContains(t, err, "ping biz.a")
	require.NoError(t, first.Ping())

	err = m.Close()
	require.ErrorIs(t, err, assert.AnError)
	assert.ErrorContains(t, err, "close biz.a")
	assert.Same(t, err, m.Close())
	assert.EqualError(t, first.Ping(), "sql: database is closed")
	assert.EqualError(t, second.Ping(), "sql: database is closed")
}

func TestRegistrationDuringClose(t *testing.T) {
	m := newManager(t, nil)
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			if i%4 == 0 {
				assert.NoError(t, m.Close())
				return
			}
			c, err := m.AddConn(t.Context(), "tenant", fmt.Sprintf("shop_%d", i), memory())
			if err != nil {
				assert.ErrorIs(t, err, mdb.ErrClosed)
				return
			}
			assert.NoError(t, m.Close())
			p, err := c.DB().DB()
			if assert.NoError(t, err) {
				assert.EqualError(t, p.Ping(), "sql: database is closed")
			}
		})
	}
	wg.Wait()
}

// poolPlugin 模拟开池后插件初始化失败或 GORM 无法解析底层池的情形。
type poolPlugin struct {
	pool *sql.DB
	wrap bool
}

// Name 返回测试插件名。
func (*poolPlugin) Name() string { return "pool_plugin" }

// Initialize 保存底层池，模拟两种不同的失败路径。
func (p *poolPlugin) Initialize(db *gorm.DB) error {
	p.pool, _ = db.DB()
	if !p.wrap {
		return assert.AnError
	}
	db.Statement.ConnPool = brokenConnector{p.pool}
	return nil
}

type brokenConnector struct{ *sql.DB }

// GetDBConn 模拟 GORM 插件的连接包装器无法返回底层池。
func (brokenConnector) GetDBConn() (*sql.DB, error) { return nil, assert.AnError }

func TestPluginFailureClosesPool(t *testing.T) {
	for _, tt := range []struct {
		name string
		wrap bool
	}{{"initialization fails", false}, {"pool resolution fails", true}} {
		t.Run(tt.name, func(t *testing.T) {
			plugin := &poolPlugin{wrap: tt.wrap}
			m := newManager(t, nil, mdb.WithGormConfig(func(cfg *gorm.Config) {
				cfg.Plugins = map[string]gorm.Plugin{plugin.Name(): plugin}
			}))
			c, err := m.AddConn(t.Context(), "orders", "master", memory())
			require.ErrorIs(t, err, assert.AnError)
			require.Nil(t, c)
			require.NotNil(t, plugin.pool)
			t.Cleanup(func() { _ = plugin.pool.Close() })
			require.EqualError(t, plugin.pool.Ping(), "sql: database is closed")
			_, err = m.Conn("orders", "master")
			require.ErrorIs(t, err, mdb.ErrConnNotFound)
		})
	}
}
