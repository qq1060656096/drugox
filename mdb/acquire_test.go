package mdb_test

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// TestAcquireConn 检查切换、失败重试和最后一个使用者释放时机。
func TestAcquireConn(t *testing.T) {
	m := newManager(t, mdb.Config{"business": {"shop": memory()}})
	first, done, err := m.AcquireConn(t.Context(), "business", "shop", mdb.ConnConfig{})
	require.NoError(t, err)
	again, finish, err := m.AcquireConn(t.Context(), "business", "shop", memory())
	require.NoError(t, err)
	require.Same(t, first, again)
	old := pool(t, first)
	require.NoError(t, first.DB().Exec("CREATE TABLE item (id INTEGER)").Error)

	cfg := memory()
	cfg.DSN = filepath.Join(t.TempDir(), "missing", "shop.db")
	c, release, err := m.AcquireConn(t.Context(), "business", "shop", cfg)
	require.Error(t, err)
	require.Nil(t, c)
	require.Nil(t, release)
	require.Same(t, first, m.MustConn("business", "shop"))
	require.NoError(t, old.Ping())

	cfg.DSN = filepath.Join(t.TempDir(), "shop.db")
	second, complete, err := m.AcquireConn(t.Context(), "business", "shop", cfg)
	require.NoError(t, err)
	require.NotSame(t, first, second)
	require.Same(t, second, m.MustConn("business", "shop"))
	_, _, err = m.AcquireConn(t.Context(), "business", "shop", mdb.ConnConfig{})
	require.ErrorIs(t, err, mdb.ErrConnNotFound)
	assert.False(t, second.DB().Migrator().HasTable("item"))
	done()
	done()
	require.NoError(t, again.DB().Exec("INSERT INTO item VALUES (1)").Error)
	finish()
	require.EqualError(t, old.Ping(), "sql: database is closed")

	complete()
	current := pool(t, second)
	require.NoError(t, current.Ping())
	third, end, err := m.AcquireConn(t.Context(), "business", "shop", memory())
	require.NoError(t, err)
	require.EqualError(t, current.Ping(), "sql: database is closed")
	require.NoError(t, m.Close())
	_, _, err = m.AcquireConn(t.Context(), "business", "shop", memory())
	require.ErrorIs(t, err, mdb.ErrClosed)
	require.NoError(t, pool(t, third).Ping())
	end()
	require.EqualError(t, pool(t, third).Ping(), "sql: database is closed")
}

// TestConcurrentAcquireConn 验证并发切换只开一个新池，旧请求可以在切换后继续执行 SQL。
func TestConcurrentAcquireConn(t *testing.T) {
	var opens atomic.Int32
	m := newManager(t, nil, mdb.WithGormConfig(func(*gorm.Config) { opens.Add(1) }))
	old, finish, err := m.AcquireConn(t.Context(), "business", "shop", memory())
	require.NoError(t, err)
	cfg := memory()
	cfg.DSN = filepath.Join(t.TempDir(), "next.db")
	var wg sync.WaitGroup
	var results [32]*mdb.Connection
	for i := range results {
		wg.Go(func() {
			c, release, err := m.AcquireConn(t.Context(), "business", "shop", cfg)
			if !assert.NoError(t, err) {
				return
			}
			defer release()
			results[i] = c
			assert.NoError(t, m.Ping(t.Context()))
		})
	}
	wg.Wait()
	assert.EqualValues(t, 2, opens.Load())
	for _, c := range results {
		assert.Same(t, m.MustConn("business", "shop"), c)
	}
	require.NoError(t, old.DB().Exec("SELECT 1").Error)
	finish()
	require.EqualError(t, pool(t, old).Ping(), "sql: database is closed")
}

// TestResolveConnLateLookup 让一批旧查询在新池登记后才返回，验证它们不会把连接切回旧地址。
func TestResolveConnLateLookup(t *testing.T) {
	var opens atomic.Int32
	m := newManager(t, nil, mdb.WithGormConfig(func(*gorm.Config) { opens.Add(1) }))
	old, finish, err := m.AcquireConn(t.Context(), "business", "shop", memory())
	require.NoError(t, err)
	defer finish()
	next := memory()
	next.DSN = filepath.Join(t.TempDir(), "new.db")
	const n = 128
	var ready, done sync.WaitGroup
	ready.Add(n)
	resume := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	var results [n]*mdb.Connection
	for i := range results {
		done.Go(func() {
			calls := 0
			c, release, err := m.ResolveConn(t.Context(), "business", func() (string, mdb.ConnConfig, error) {
				calls++
				if calls == 1 {
					ready.Done()
					<-resume
					return "shop", memory(), nil
				}
				return "shop", next, nil
			})
			if assert.NoError(t, err) {
				defer release()
				results[i] = c
			}
			assert.Equal(t, 2, calls)
		})
	}
	ready.Wait()
	current, release, err := m.AcquireConn(t.Context(), "business", "shop", next)
	require.NoError(t, err)
	defer release()
	unblock()
	done.Wait()
	for _, got := range results {
		assert.Same(t, current, got)
	}
	require.EqualValues(t, 2, opens.Load())
	require.Same(t, current, m.MustConn("business", "shop"))
	require.NoError(t, old.DB().Exec("SELECT 1").Error)
	finish()
	require.EqualError(t, pool(t, old).Ping(), "sql: database is closed")

	// 登记表确实改回原地址时，应当允许正常切回。
	back, end, err := m.ResolveConn(t.Context(), "business", func() (string, mdb.ConnConfig, error) {
		return "shop", memory(), nil
	})
	require.NoError(t, err)
	defer end()
	assert.NotSame(t, current, back)
	assert.EqualValues(t, 3, opens.Load())
}

// TestResolveConnOtherPool 验证其他库换池时，本次查询不需要重读。
func TestResolveConnOtherPool(t *testing.T) {
	m := newManager(t, mdb.Config{"business": {"shop": memory()}})
	next := memory()
	next.DSN = filepath.Join(t.TempDir(), "next.db")
	calls := 0
	c, release, err := m.ResolveConn(t.Context(), "business", func() (string, mdb.ConnConfig, error) {
		calls++
		if calls == 1 {
			_, err := m.AddConn(t.Context(), "business", "other", memory())
			require.NoError(t, err)
		}
		return "shop", next, nil
	})
	require.NoError(t, err)
	defer release()
	assert.Same(t, m.MustConn("business", "shop"), c)
	assert.Equal(t, 1, calls)
}
