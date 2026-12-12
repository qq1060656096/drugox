package mdb_test

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

func TestNewInvalidConfig(t *testing.T) {
	m, err := mdb.New(mdb.Config{"default": {"default": {Driver: "pg", DSN: fakeDSN}}})
	require.ErrorIs(t, err, mdb.ErrUnknownDriver)
	assert.Nil(t, m)
}

// TestNewClosesOnFailure 验证某个连接打开失败时，已经打开的连接池会被关闭。
func TestNewClosesOnFailure(t *testing.T) {
	okDSN := "root@tcp(127.0.0.1:1)/close_on_failure"
	cfg := mdb.Config{"a": {
		"c1": {Driver: fakeDriverName, DSN: okDSN},
		"c2": {Driver: fakeDriverName, DSN: "invalid dsn"}, // 按连接名排序，c1 先打开
	}}
	m, err := mdb.New(cfg, mdb.WithGormConfig(noPing))
	require.ErrorContains(t, err, "mdb: open a.c2: ")
	assert.Nil(t, m)

	v, ok := opened.Load(okDSN)
	require.True(t, ok, "c1 should have been opened")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err = v.(*sql.DB).Conn(ctx)
	assert.EqualError(t, err, "sql: database is closed")
}

// TestNewConnPoolError 验证连接池打开后取不到 *sql.DB 时，New 返回带连接路径的错误。
func TestNewConnPoolError(t *testing.T) {
	cc, _ := brokenConn(t, true)
	m, err := mdb.New(mdb.Config{"default": {"default": cc}})
	require.ErrorIs(t, err, errBrokenPool)
	assert.EqualError(t, err, "mdb: open default.default: fake_broken: no sql.DB")
	assert.Nil(t, m)
}

func TestManagerConn(t *testing.T) {
	m := newManager(t, mdb.Config{
		"default":  {"default": fakeConn()},
		"business": {"cluster_1": fakeConn("t1")},
	})
	tests := []struct {
		name    string
		group   string
		conn    string
		wantErr error
	}{
		{name: "single-database connection", group: "default", conn: "default"},
		{name: "a connection with db_names can also return its pool", group: "business", conn: "cluster_1"},
		{name: "group does not exist", group: "nope", conn: "default", wantErr: mdb.ErrGroupNotFound},
		{name: "connection does not exist", group: "default", conn: "nope", wantErr: mdb.ErrConnNotFound},
		{name: "does not fall back to another group", group: "business", conn: "default", wantErr: mdb.ErrConnNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := m.Conn(tt.group, tt.conn)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Nil(t, db)
				assert.Panics(t, func() { m.MustConn(tt.group, tt.conn) })
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, db)
			assert.Same(t, db, m.MustConn(tt.group, tt.conn), "the same connection returns the same pool every time")
		})
	}
}

func TestManagerDefault(t *testing.T) {
	t.Run("default connection", func(t *testing.T) {
		m := newManager(t, mdb.Config{"default": {"default": fakeConn(), "other": fakeConn()}})
		db, err := m.Default()
		require.NoError(t, err)
		assert.Same(t, m.MustConn("default", "default"), db)
		assert.Same(t, db, m.MustDefault())
	})

	tests := []struct {
		name    string
		cfg     mdb.Config
		wantErr error
	}{
		{name: "no default group", cfg: mdb.Config{"business": {"default": fakeConn()}}, wantErr: mdb.ErrGroupNotFound},
		{name: "no default connection", cfg: mdb.Config{"default": {"main": fakeConn()}}, wantErr: mdb.ErrConnNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newManager(t, tt.cfg)
			db, err := m.Default()
			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, db)
			assert.Panics(t, func() { m.MustDefault() })
		})
	}
}

func TestManagerGroupsConns(t *testing.T) {
	m := newManager(t, mdb.Config{
		"default":  {"default": fakeConn()},
		"business": {"cluster_2": fakeConn(), "cluster_1": fakeConn(), "cluster_10": fakeConn()},
	})
	assert.Equal(t, []string{"business", "default"}, m.Groups())

	tests := []struct {
		name    string
		group   string
		want    []string
		wantErr error
	}{
		{name: "sorted", group: "business", want: []string{"cluster_1", "cluster_10", "cluster_2"}},
		{name: "single connection", group: "default", want: []string{"default"}},
		{name: "group does not exist", group: "nope", wantErr: mdb.ErrGroupNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := m.Conns(tt.group)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestManagerPoolSettings(t *testing.T) {
	m := newManager(t, mdb.Config{"default": {
		"limited":   {Driver: fakeDriverName, DSN: fakeDSN, MaxOpenConns: 7, MaxIdleConns: 7, ConnMaxLifetime: 60, ConnMaxIdleTime: 30},
		"unlimited": fakeConn(),
	}})
	tests := []struct {
		conn        string
		wantMaxOpen int
	}{
		{conn: "limited", wantMaxOpen: 7},
		{conn: "unlimited", wantMaxOpen: 0}, // 0 保持 database/sql 的默认值：不限制
	}
	for _, tt := range tests {
		t.Run(tt.conn, func(t *testing.T) {
			stats := sqlDB(t, m.MustConn("default", tt.conn)).Stats()
			assert.Equal(t, tt.wantMaxOpen, stats.MaxOpenConnections)
		})
	}
}

// TestWithGormConfig 验证每个连接都有自己的 gorm 配置，fn 对每个连接各调用一次，多个 fn 按顺序调用。
func TestWithGormConfig(t *testing.T) {
	var calls []string
	configs := map[*gorm.Config]bool{}
	m := newManager(t, mdb.Config{"default": {"a": fakeConn(), "b": fakeConn()}},
		mdb.WithGormConfig(func(c *gorm.Config) {
			calls = append(calls, "first")
			assert.NotNil(t, c.Logger, "Logger should already be set when called")
			configs[c] = true
		}),
		mdb.WithGormConfig(func(c *gorm.Config) {
			calls = append(calls, "second")
			c.SkipDefaultTransaction = true
		}),
		mdb.WithGormConfig(nil),
	)
	assert.Equal(t, []string{"first", "second", "first", "second"}, calls)
	assert.Len(t, configs, 2, "each connection should have its own *gorm.Config")
	for _, name := range []string{"a", "b"} {
		assert.True(t, m.MustConn("default", name).SkipDefaultTransaction, name)
	}
}

// TestWithLogger 验证 gorm 的错误日志写到 WithLogger 给的 logger。
func TestWithLogger(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewTextHandler(&buf, nil))
	m := newManager(t, mdb.Config{"default": {"default": fakeConn()}}, mdb.WithLogger(l))

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// fakeDSN 指向没有服务的端口，执行语句会失败，gorm 记录一条错误日志
	err := m.MustConn("default", "default").WithContext(ctx).Exec("SELECT 1").Error
	require.Error(t, err)
	assert.Contains(t, buf.String(), "level=ERROR")
	assert.Contains(t, buf.String(), "SELECT 1")
}

func TestManagerClose(t *testing.T) {
	m, err := mdb.New(mdb.Config{"default": {"a": fakeConn(), "b": fakeConn()}}, mdb.WithGormConfig(noPing))
	require.NoError(t, err)

	require.NoError(t, m.Close())
	require.NoError(t, m.Close(), "calling Close more than once is safe")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, name := range []string{"a", "b"} {
		_, err := sqlDB(t, m.MustConn("default", name)).Conn(ctx)
		assert.EqualError(t, err, "sql: database is closed", name)
	}
}

// TestManagerCloseConnPoolError 验证某个连接池取不到 *sql.DB 时，Close 报告这个连接，
// 其他连接池照常关闭，再次调用返回同样的错误。
func TestManagerCloseConnPoolError(t *testing.T) {
	broken, st := brokenConn(t, false)
	m, err := mdb.New(mdb.Config{"default": {"a": sqliteConn(t.TempDir(), "a.db"), "b": broken}})
	require.NoError(t, err)
	a := sqlDB(t, m.MustConn("default", "a"))
	st.broken.Store(true)

	err = m.Close()
	require.ErrorIs(t, err, errBrokenPool)
	assert.EqualError(t, err, "mdb: close default.b: fake_broken: no sql.DB")
	assert.Equal(t, err, m.Close(), "later calls return the first result")
	assert.EqualError(t, a.Ping(), "sql: database is closed", "the other connection is still closed")
}

// TestManagerPing 验证 Ping 逐个 ping 所有连接池，错误带上连接路径、包装原错误，按连接顺序合并。
// 子测试按顺序执行，最后一个会关闭一个连接池。
func TestManagerPing(t *testing.T) {
	dir := t.TempDir()
	m := newManager(t, mdb.Config{
		"local":  {"b": sqliteConn(dir, "b.db"), "a": sqliteConn(dir, "a.db")},
		"remote": {"c": sqliteConn(dir, "c.db")},
	})

	t.Run("all connections reachable", func(t *testing.T) {
		assert.NoError(t, m.Ping(t.Context()))
	})

	t.Run("errors are joined in connection order and wrap the cause", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := m.Ping(ctx)
		require.ErrorIs(t, err, context.Canceled)
		assert.EqualError(t, err, "mdb: ping local.a: context canceled\n"+
			"mdb: ping local.b: context canceled\n"+
			"mdb: ping remote.c: context canceled")
	})

	t.Run("only the failing connection is reported", func(t *testing.T) {
		require.NoError(t, sqlDB(t, m.MustConn("local", "b")).Close())
		assert.EqualError(t, m.Ping(t.Context()), "mdb: ping local.b: sql: database is closed")
	})
}

// TestManagerPingConnPoolError 验证取不到 *sql.DB 的连接池在 Ping 时报错，不会 panic。
func TestManagerPingConnPoolError(t *testing.T) {
	broken, st := brokenConn(t, false)
	m := newManager(t, mdb.Config{"default": {"a": sqliteConn(t.TempDir(), "a.db"), "b": broken}})
	require.NoError(t, m.Ping(t.Context()))

	st.broken.Store(true)
	err := m.Ping(t.Context())
	require.ErrorIs(t, err, errBrokenPool)
	assert.EqualError(t, err, "mdb: ping default.b: fake_broken: no sql.DB")
}
