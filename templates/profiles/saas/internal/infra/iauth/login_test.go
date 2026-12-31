package iauth

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// TestLoginGateLoad 模拟 16 个名额只分到 4.6 核，验证只收回归还的名额，
// 负载恢复时逐步放行，空闲后新一批可用全部名额。
func TestLoginGateLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cpu time.Duration
		g := newLoginGate(16, func() (time.Duration, bool) { return cpu, true })
		for range 16 {
			require.NoError(t, g.acquire(t.Context()))
		}
		g.release()
		require.NoError(t, g.acquire(t.Context()))
		time.Sleep(loginSamplePeriod)
		cpu += 460 * time.Millisecond
		for range 11 {
			g.release()
			require.Empty(t, g.free)
		}
		require.Equal(t, 5, g.limit)
		g.release()
		require.NoError(t, g.acquire(t.Context()))

		time.Sleep(loginSamplePeriod)
		cpu += 490 * time.Millisecond
		g.release()
		require.Equal(t, 6, g.limit)
		require.Len(t, g.free, 2)
		for range 4 {
			g.release()
		}
		require.Len(t, g.free, 16)
		require.True(t, g.since.IsZero())
	})
}

// TestLoginGateSampling 检查小实例、轻载、短暂波动、持续争用和采样失败。
func TestLoginGateSampling(t *testing.T) {
	for n := 1; n <= 4; n++ {
		require.Nil(t, newLoginGate(n, nil))
	}
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		g := newLoginGate(8, func() (time.Duration, bool) {
			calls++
			return time.Duration(calls) * time.Millisecond, calls < 3
		})
		for range 2 {
			require.NoError(t, g.acquire(t.Context()))
		}
		g.release()
		require.Zero(t, calls)
		for range 7 {
			require.NoError(t, g.acquire(t.Context()))
		}
		g.release()
		require.NoError(t, g.acquire(t.Context()))
		time.Sleep(loginSamplePeriod / 2)
		g.release()
		require.Equal(t, 1, calls)
		require.NoError(t, g.acquire(t.Context()))
		time.Sleep(loginSamplePeriod / 2)
		for range 4 {
			g.release()
		}
		require.Equal(t, minLoginChecks, g.limit)
		time.Sleep(loginSamplePeriod)
		g.release()
		require.Equal(t, 8, g.limit)
		require.Len(t, g.free, 5)
	})
}

// TestLoginGateCancel 检查并发排队的请求取消后不占用名额。
func TestLoginGateCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newLoginGate(8, func() (time.Duration, bool) { return 0, true })
		for range 8 {
			require.NoError(t, g.acquire(t.Context()))
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		results := make(chan error, 16)
		for range 16 {
			go func() { results <- g.acquire(ctx) }()
		}
		synctest.Wait()
		require.Empty(t, results)
		cancel()
		for range 16 {
			require.ErrorIs(t, <-results, context.Canceled)
		}
		for range 8 {
			go g.release()
		}
		synctest.Wait()
		require.ErrorIs(t, g.acquire(ctx), context.Canceled)
		require.Len(t, g.free, 8)
	})
}
