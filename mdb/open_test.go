package mdb_test

import (
	"context"
	"database/sql"
	"fmt"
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

// stuckDriver 模拟挂起的数据库。初始化时等待以 DSN 登记的 stuckServer，不响应 ctx。
type stuckDriver struct{ sqlite.Driver }

const stuckDriverName = "test_stuck"

func init() { mdb.Register(stuckDriverName, stuckDriver{}) }

// stuckServer 记录开池次数和最近打开的池，resume 收到结果后才应答一次开池。
type stuckServer struct {
	opens  atomic.Int32
	resume chan error
	pool   atomic.Pointer[sql.DB]
}

var stuckServers sync.Map

type stuckDialect struct {
	gorm.Dialector
	server *stuckServer
}

// Dialector 返回会等待 DSN 对应的 stuckServer 的方言。
func (d stuckDriver) Dialector(ctx context.Context, dsn string) gorm.Dialector {
	server, _ := stuckServers.Load(dsn)
	return stuckDialect{d.Driver.Dialector(ctx, ":memory:"), server.(*stuckServer)}
}

// Initialize 等到应答后打开独立的内存库。
func (d stuckDialect) Initialize(db *gorm.DB) error {
	d.server.opens.Add(1)
	if err := <-d.server.resume; err != nil {
		return err
	}
	if err := d.Dialector.Initialize(db); err != nil {
		return err
	}
	d.server.pool.Store(db.ConnPool.(*sql.DB))
	return nil
}

func newStuckServer(t *testing.T, name string) (*stuckServer, mdb.ConnConfig) {
	t.Helper()
	s := &stuckServer{resume: make(chan error)}
	dsn := t.Name() + "/" + name
	stuckServers.Store(dsn, s)
	t.Cleanup(func() { stuckServers.Delete(dsn) })
	return s, mdb.ConnConfig{Driver: stuckDriverName, DSN: dsn, MaxOpenConns: 1}
}

func (s *stuckServer) waitOpens(t *testing.T, n int32) {
	t.Helper()
	require.Eventually(t, func() bool { return s.opens.Load() == n }, 3*time.Second, time.Millisecond)
}

func (s *stuckServer) respond(t *testing.T, err error) {
	t.Helper()
	select {
	case s.resume <- err:
	case <-time.After(3 * time.Second):
		t.Fatal("no pool is waiting for the server")
	}
}

// requireLatePoolClosed 让已经放弃的开池成功，检查晚到的池被关闭。
func (s *stuckServer) requireLatePoolClosed(t *testing.T) {
	t.Helper()
	s.respond(t, nil)
	require.Eventually(t, func() bool {
		p := s.pool.Load()
		return p != nil && p.Ping() != nil
	}, 3*time.Second, time.Millisecond)
	require.EqualError(t, s.pool.Load().Ping(), "sql: database is closed")
}

type acquired struct {
	conn    *mdb.Connection
	release func()
	err     error
}

func acquireAsync(ctx context.Context, m *mdb.Manager, name string, cfg mdb.ConnConfig) <-chan acquired {
	ch := make(chan acquired, 1)
	go func() {
		c, release, err := m.AcquireConn(ctx, "business", name, cfg)
		ch <- acquired{c, release, err}
	}()
	return ch
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

// TestStuckDatabaseDoesNotBlockOthers 验证一个库挂起时，其他库的首次开池、换池和关闭管理器都不用等它。
func TestStuckDatabaseDoesNotBlockOthers(t *testing.T) {
	m := newManager(t, mdb.Config{"business": {"b1": memory()}})
	server, cfg := newStuckServer(t, "b2")
	stuck := acquireAsync(t.Context(), m, "b2", cfg)
	server.waitOpens(t, 1)

	got := receive(t, acquireAsync(t.Context(), m, "b3", memory()))
	require.NoError(t, got.err)
	defer got.release()
	next := memory()
	next.MaxIdleConns = 1
	got = receive(t, acquireAsync(t.Context(), m, "b1", next))
	require.NoError(t, got.err)
	defer got.release()
	added := make(chan error, 1)
	go func() {
		_, err := m.AddConn(t.Context(), "business", "b4", memory())
		added <- err
	}()
	require.NoError(t, receive(t, added))

	closed := make(chan error, 1)
	go func() { closed <- m.Close() }()
	require.NoError(t, receive(t, closed))
	require.ErrorIs(t, receive(t, stuck).err, mdb.ErrClosed)
	server.requireLatePoolClosed(t)
}

// TestOpenCanceled 验证调用取消后立即返回，没有调用再等时放弃开池，数据库恢复后可以重新打开。
func TestOpenCanceled(t *testing.T) {
	for _, tt := range []struct {
		name string
		open func(context.Context, *mdb.Manager, mdb.ConnConfig) error
	}{
		{"add", func(ctx context.Context, m *mdb.Manager, cfg mdb.ConnConfig) error {
			_, err := m.AddConn(ctx, "business", "shop", cfg)
			return err
		}},
		{"acquire", func(ctx context.Context, m *mdb.Manager, cfg mdb.ConnConfig) error {
			_, _, err := m.AcquireConn(ctx, "business", "shop", cfg)
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newManager(t, nil)
			server, cfg := newStuckServer(t, "shop")
			ctx, cancel := context.WithCancel(t.Context())
			result := make(chan error, 1)
			go func() { result <- tt.open(ctx, m, cfg) }()
			server.waitOpens(t, 1)
			cancel()
			err := receive(t, result)
			require.ErrorIs(t, err, context.Canceled)
			require.ErrorContains(t, err, "mdb: open business.shop")

			// 前一次还没有应答，恢复后的新请求也不必等它。
			_, err = m.AddConn(t.Context(), "business", "shop", memory())
			require.NoError(t, err)
			server.requireLatePoolClosed(t)
			require.NoError(t, pool(t, m.MustConn("business", "shop")).Ping())
		})
	}
}

// TestOpenShared 验证并发首开只开一次并共用结果，发起的调用取消后，其他调用仍能等到结果。
func TestOpenShared(t *testing.T) {
	const n = 16
	for _, want := range []error{nil, assert.AnError} {
		t.Run(fmt.Sprint(want), func(t *testing.T) {
			m := newManager(t, nil)
			server, cfg := newStuckServer(t, "shop")
			ctx, cancel := context.WithCancel(t.Context())
			first := acquireAsync(ctx, m, "shop", cfg)
			server.waitOpens(t, 1)
			var lookups sync.WaitGroup
			lookups.Add(n)
			results := make(chan acquired, n)
			for range n {
				go func() {
					c, release, err := m.ResolveConn(t.Context(), "business", func() (string, mdb.ConnConfig, error) {
						lookups.Done()
						return "shop", cfg, nil
					})
					results <- acquired{c, release, err}
				}()
			}
			lookups.Wait()
			// 等其余调用排到同一次开池上，再取消最早的调用。
			time.Sleep(20 * time.Millisecond)
			cancel()
			require.ErrorIs(t, receive(t, first).err, context.Canceled)
			server.respond(t, want)
			for range n {
				got := receive(t, results)
				require.ErrorIs(t, got.err, want)
				if want == nil {
					assert.Same(t, m.MustConn("business", "shop"), got.conn)
					got.release()
				}
			}
			assert.EqualValues(t, 1, server.opens.Load())
		})
	}
}

// TestAcquireConnAfterAddressChange 验证地址改变后的请求排在旧地址的开池之后，等待可以取消，旧地址失败后打开新地址。
func TestAcquireConnAfterAddressChange(t *testing.T) {
	m := newManager(t, nil)
	server, cfg := newStuckServer(t, "old")
	stuck := acquireAsync(t.Context(), m, "shop", cfg)
	server.waitOpens(t, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, _, err := m.AcquireConn(ctx, "business", "shop", memory())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	next := acquireAsync(t.Context(), m, "shop", memory())
	server.respond(t, assert.AnError)
	require.ErrorIs(t, receive(t, stuck).err, assert.AnError)
	got := receive(t, next)
	require.NoError(t, got.err)
	defer got.release()
	assert.Same(t, m.MustConn("business", "shop"), got.conn)
}

// TestOpenTimeout 验证调用方没有期限时，数据库一直不应答也会按 open_timeout 失败，晚到的池被关闭。
func TestOpenTimeout(t *testing.T) {
	server, cfg := newStuckServer(t, "shop")
	cfg.OpenTimeout = 1
	start := time.Now()
	m, err := mdb.New(t.Context(), mdb.Config{"business": {"shop": cfg}})
	require.Nil(t, m)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.EqualError(t, err, "mdb: open business.shop: no response within 1s (open_timeout): context deadline exceeded")
	require.Less(t, time.Since(start), 3*time.Second)
	server.requireLatePoolClosed(t)
}

// TestOpenCancelCause 验证错误带上调用方给出的取消原因，仍能识别为取消。
func TestOpenCancelCause(t *testing.T) {
	server, cfg := newStuckServer(t, "shop")
	ctx, cancel := context.WithCancelCause(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := mdb.New(ctx, mdb.Config{"business": {"shop": cfg}})
		result <- err
	}()
	server.waitOpens(t, 1)
	cancel(assert.AnError)
	err := receive(t, result)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, assert.AnError)
	server.requireLatePoolClosed(t)
}
