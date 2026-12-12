package mcache_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mtenant"
)

// TestRememberMerge 验证同一个 key 的并发调用只执行一次 fn，每个调用方拿到各自解码的值。
func TestRememberMerge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newBin(t, "")
		release := make(chan struct{})
		var calls atomic.Int32
		fn := func(context.Context) (map[string]int, error) {
			calls.Add(1)
			<-release
			return map[string]int{"n": 1}, nil
		}

		const n = 5
		results := make([]map[string]int, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				v, err := mcache.Remember(ctx, c, "k", 0, fn)
				assert.NoError(t, err)
				results[i] = v
			})
		}
		synctest.Wait()
		assert.Equal(t, int32(1), calls.Load(), "concurrent calls run fn only once")
		close(release)
		wg.Wait()

		results[0]["n"] = 100 // 修改自己拿到的值不影响其他调用方
		for _, r := range results[1:] {
			assert.Equal(t, map[string]int{"n": 1}, r)
		}
		v, err := mcache.GetJSON[map[string]int](ctx, c, "k")
		require.NoError(t, err)
		assert.Equal(t, map[string]int{"n": 1}, v, "the result was stored in the cache")

		_, err = mcache.Remember(ctx, c, "k", 0, fn)
		require.NoError(t, err)
		assert.Equal(t, int32(1), calls.Load(), "later calls hit the cache and do not call fn")
	})
}

// TestRememberMergeByFullKey 验证按完整 key 合并：不同租户的同名 key 不合并，fn 的 ctx 里还有租户 ID。
func TestRememberMergeByFullKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBin(t, mcache.ScopeTenant)
		release := make(chan struct{})
		var calls atomic.Int32
		fn := func(ctx context.Context) (string, error) {
			calls.Add(1)
			<-release
			id, _ := mtenant.IDFromContext(ctx)
			return id, nil
		}

		ids := []string{"t1", "t1", "t2", "t2"}
		got := make([]string, len(ids))
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Go(func() {
				v, err := mcache.Remember(ctxWithTenant(id), c, "k", 0, fn)
				assert.NoError(t, err)
				got[i] = v
			})
		}
		synctest.Wait()
		assert.Equal(t, int32(2), calls.Load(), "runs once per tenant")
		close(release)
		wg.Wait()
		assert.Equal(t, ids, got, "each tenant gets its own value")
	})
}

// TestRememberCallerCancel 验证调用方的 ctx 取消时立即返回，fn 不跟着取消，其他调用方照常拿到结果。
func TestRememberCallerCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newBin(t, "")
		release := make(chan struct{})
		fnCtx := make(chan context.Context, 1)
		fn := func(ctx context.Context) (int, error) {
			fnCtx <- ctx
			<-release
			return 1, nil
		}

		ctx1, cancel := context.WithCancel(context.Background())
		err1 := make(chan error, 1)
		go func() {
			_, err := mcache.Remember(ctx1, c, "k", 0, fn)
			err1 <- err
		}()
		synctest.Wait() // 第一个调用方发起计算
		type result struct {
			v   int
			err error
		}
		res2 := make(chan result, 1)
		go func() {
			v, err := mcache.Remember(context.Background(), c, "k", 0, fn)
			res2 <- result{v, err}
		}()
		synctest.Wait()

		cancel()
		require.ErrorIs(t, <-err1, context.Canceled, "returns immediately when the caller's own ctx is canceled")
		assert.NoError(t, (<-fnCtx).Err(), "fn's ctx is not canceled with the first caller")

		close(release)
		r := <-res2
		require.NoError(t, r.err)
		assert.Equal(t, 1, r.v, "other callers still get the result")
		got, err := mcache.GetJSON[int](context.Background(), c, "k")
		require.NoError(t, err)
		assert.Equal(t, 1, got, "fn keeps running and stores the result")
	})
}

// TestRememberMergeFailure 验证 fn 出错或 panic 时所有在等的调用方都收到错误，不写缓存，下次调用重新执行 fn。
func TestRememberMergeFailure(t *testing.T) {
	errLoad := errors.New("load failed")
	tests := []struct {
		name    string
		fail    func() (int, error)
		wantIs  error
		wantErr string
	}{
		{name: "fn fails", fail: func() (int, error) { return 0, errLoad }, wantIs: errLoad, wantErr: "load failed"},
		{name: "fn panic", fail: func() (int, error) { panic("boom") }, wantErr: `mcache: remember "b:k" panicked: boom`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				c := newBin(t, "")
				release := make(chan struct{})
				var calls atomic.Int32
				fn := func(context.Context) (int, error) {
					if calls.Add(1) == 1 {
						<-release
						return tt.fail()
					}
					return 2, nil
				}

				errs := make(chan error, 2)
				for range 2 {
					go func() {
						_, err := mcache.Remember(ctx, c, "k", 0, fn)
						errs <- err
					}()
				}
				synctest.Wait()
				close(release)
				for range 2 {
					err := <-errs
					require.ErrorContains(t, err, tt.wantErr)
					if tt.wantIs != nil {
						assert.ErrorIs(t, err, tt.wantIs)
					}
				}
				assert.Equal(t, int32(1), calls.Load())
				_, err := c.Get(ctx, "k")
				require.ErrorIs(t, err, mcache.ErrMiss, "does not cache on failure")

				v, err := mcache.Remember(ctx, c, "k", 0, fn)
				require.NoError(t, err)
				assert.Equal(t, 2, v, "the next call runs fn again")
			})
		})
	}
}

// wrappedCache 包装 Manager 返回的 bin，模拟用户自己实现的 Cache。
type wrappedCache struct{ mcache.Cache }

// TestRememberNotBin 验证 c 不是 Manager 返回的 bin 时不合并，其他规则照旧。
func TestRememberNotBin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := wrappedCache{newBin(t, "")}
		release := make(chan struct{})
		var calls atomic.Int32
		fn := func(context.Context) (int, error) {
			calls.Add(1)
			<-release
			return 1, nil
		}

		errs := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := mcache.Remember(ctx, c, "k", 0, fn)
				errs <- err
			}()
		}
		synctest.Wait()
		assert.Equal(t, int32(2), calls.Load(), "not coalesced")
		close(release)
		for range 2 {
			require.NoError(t, <-errs)
		}
		got, err := mcache.GetJSON[int](ctx, c, "k")
		require.NoError(t, err)
		assert.Equal(t, 1, got)
	})
}
