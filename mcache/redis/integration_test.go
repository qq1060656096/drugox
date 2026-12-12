//go:build integration

package redis

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mtenant"
)

// randomPrefix 返回本次测试独占的随机 key 前缀（不带结尾的冒号）。
func randomPrefix() string {
	return "drugox_test_cache_" + strings.ToLower(rand.Text())
}

// newTestClient 连接测试用 Redis，返回客户端和本次测试独占的随机 key 前缀（带结尾的冒号）。
// 测试结束时删除这个前缀下的所有 key 并关闭客户端。
func newTestClient(t *testing.T) (*goredis.Client, string) {
	t.Helper()
	client := goredis.NewClient(&goredis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = client.Close() })
	prefix := randomPrefix() + ":"
	cleanupPrefix(t, client, prefix) // Cleanup 后注册的先执行，先删 key 再关闭客户端
	return client, prefix
}

// cleanupPrefix 在测试结束时删除 prefix 开头的所有 key。
func cleanupPrefix(t *testing.T, client goredis.UniversalClient, prefix string) {
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		assert.NoError(t, New(client).DeletePrefix(ctx, prefix))
	})
}

// testCtx 返回测试用的带超时的 ctx。
func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// scanKeys 返回 Redis 里以 prefix 开头的所有 key，排好序。
func scanKeys(t *testing.T, ctx context.Context, c goredis.Cmdable, prefix string) []string {
	t.Helper()
	iter := c.Scan(ctx, 0, globEscaper.Replace(prefix)+"*", scanCount).Iterator()
	keys := slices.Sorted(iter.Vals(ctx))
	require.NoError(t, iter.Err())
	return keys
}

func TestIntegrationStore(t *testing.T) {
	client, p := newTestClient(t)
	s := New(client)
	ctx := testCtx(t)

	_, err := s.Get(ctx, p+"k")
	require.ErrorIs(t, err, mcache.ErrMiss)

	require.NoError(t, s.Set(ctx, p+"k", []byte("v"), 0))
	got, err := s.Get(ctx, p+"k")
	require.NoError(t, err)
	assert.Equal(t, "v", string(got))

	require.NoError(t, s.Set(ctx, p+"k2", []byte("v2"), 0))
	require.NoError(t, s.Set(ctx, p+"k3", []byte("v3"), 0))
	require.NoError(t, s.Delete(ctx, p+"k", p+"k2", p+"missing"), "missing keys are ignored")
	assert.Equal(t, []string{p + "k3"}, scanKeys(t, ctx, client, p))
}

// TestIntegrationStoreTTL 验证写入的过期时间，特别是 ttl 小于 0 时是不过期，而不是 go-redis 的 KEEPTTL。
func TestIntegrationStoreTTL(t *testing.T) {
	client, p := newTestClient(t)
	s := New(client)
	ctx := testCtx(t)

	tests := []struct {
		name    string
		old     time.Duration // 先用这个过期时间写入，0 表示不预先写入
		ttl     time.Duration
		wantMin time.Duration // PTTL 的范围；-1 表示不过期
		wantMax time.Duration
	}{
		{name: "seconds", ttl: time.Hour, wantMin: time.Hour - time.Minute, wantMax: time.Hour},
		{name: "milliseconds", ttl: 1500 * time.Millisecond, wantMin: time.Millisecond, wantMax: 1500 * time.Millisecond},
		{name: "0 never expires", ttl: 0, wantMin: -1, wantMax: -1},
		{name: "0 overrides the previous expiry", old: time.Hour, ttl: 0, wantMin: -1, wantMax: -1},
		{name: "negative overrides the previous expiry", old: time.Hour, ttl: -time.Second, wantMin: -1, wantMax: -1},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := fmt.Sprintf("%sttl:%d", p, i)
			if tt.old > 0 {
				require.NoError(t, s.Set(ctx, key, []byte("old"), tt.old))
			}
			require.NoError(t, s.Set(ctx, key, []byte("v"), tt.ttl))
			got, err := client.PTTL(ctx, key).Result()
			require.NoError(t, err)
			assert.GreaterOrEqual(t, got, tt.wantMin)
			assert.LessOrEqual(t, got, tt.wantMax)
		})
	}

	t.Run("expiry", func(t *testing.T) {
		require.NoError(t, s.Set(ctx, p+"short", []byte("v"), 100*time.Millisecond))
		assert.Eventually(t, func() bool {
			_, err := s.Get(ctx, p+"short")
			return errors.Is(err, mcache.ErrMiss)
		}, 5*time.Second, 20*time.Millisecond)
	})
}

// TestIntegrationStoreMulti 验证 GetMulti 只返回命中的 key，SetMulti 每项单独的过期时间
// （小于 0 时覆盖原来的过期时间，而不是 go-redis 的 KEEPTTL）。
func TestIntegrationStoreMulti(t *testing.T) {
	client, p := newTestClient(t)
	s := New(client)
	ctx := testCtx(t)

	got, err := s.GetMulti(ctx, p+"a", p+"b")
	require.NoError(t, err)
	assert.Empty(t, got, "no error when nothing is found")

	require.NoError(t, s.Set(ctx, p+"keep", []byte("old"), time.Hour))
	require.NoError(t, s.SetMulti(ctx, map[string]mcache.Item{
		p + "a":    {Value: []byte("1"), TTL: time.Hour},
		p + "b":    {Value: []byte("2")},
		p + "keep": {Value: []byte("3"), TTL: -time.Second},
	}))
	got, err = s.GetMulti(ctx, p+"a", p+"missing", p+"b", p+"keep")
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{p + "a": []byte("1"), p + "b": []byte("2"), p + "keep": []byte("3")}, got)

	ttl, err := client.PTTL(ctx, p+"a").Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, time.Hour-time.Minute)
	assert.Equal(t, time.Duration(-1), client.PTTL(ctx, p+"b").Val(), "TTL 0 never expires")
	assert.Equal(t, time.Duration(-1), client.PTTL(ctx, p+"keep").Val(), "negative TTL overrides the previous expiry")
}

// scanCounter 是统计 SCAN 命令次数的 go-redis hook。
type scanCounter struct{ n atomic.Int64 }

func (h *scanCounter) DialHook(next goredis.DialHook) goredis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (h *scanCounter) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		if cmd.Name() == "scan" {
			h.n.Add(1)
		}
		return next(ctx, cmd)
	}
}

func (h *scanCounter) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

// TestIntegrationDeletePrefix 插入超过一批 SCAN 数量的 key，验证 DeletePrefix 分批删除干净，
// 并且只删除这个前缀（前缀里的通配符按字面匹配）。
func TestIntegrationDeletePrefix(t *testing.T) {
	client, p := newTestClient(t)
	counter := &scanCounter{}
	client.AddHook(counter)
	s := New(client)
	ctx := testCtx(t)

	n := 2*scanCount + 1
	_, err := client.Pipelined(ctx, func(pipe goredis.Pipeliner) error {
		for i := range n {
			pipe.Set(ctx, fmt.Sprintf("%sbin:%d", p, i), "v", 0)
		}
		for _, k := range []string{"bin_v2:1", "bi:1", "b*n:1", "bxn:1"} {
			pipe.Set(ctx, p+k, "v", 0)
		}
		return nil
	})
	require.NoError(t, err)
	require.Len(t, scanKeys(t, ctx, client, p+"bin:"), n)

	counter.n.Store(0)
	require.NoError(t, s.DeletePrefix(ctx, p+"bin:"))
	assert.GreaterOrEqual(t, counter.n.Load(), int64(2), "should SCAN in several batches")
	assert.Empty(t, scanKeys(t, ctx, client, p+"bin:"))
	assert.Equal(t, []string{p + "b*n:1", p + "bi:1", p + "bin_v2:1", p + "bxn:1"}, scanKeys(t, ctx, client, p))

	require.NoError(t, s.DeletePrefix(ctx, p+"b*n:"))
	assert.Equal(t, []string{p + "bi:1", p + "bin_v2:1", p + "bxn:1"}, scanKeys(t, ctx, client, p), "* should match literally")
}

// TestIntegrationBin 通过 mcache.New 走完整流程，验证 Redis 里的完整 key、默认过期时间和 DeleteAll。
func TestIntegrationBin(t *testing.T) {
	rdb := goredis.NewClient(&goredis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	clients := func(name string) (goredis.UniversalClient, error) {
		if name == "default" {
			return rdb, nil
		}
		return nil, fmt.Errorf("redis client %q not found", name)
	}

	prefix := randomPrefix()
	cleanupPrefix(t, rdb, prefix+":")
	m, err := mcache.New(mcache.Config{Prefix: prefix, Bins: map[string]mcache.BinConfig{
		"pages": {Driver: Name, TTL: time.Hour, Options: map[string]any{"connection": "default"}},
		"tn":    {Driver: Name, Scope: mcache.ScopeTenant, Options: map[string]any{"connection": "default"}},
	}}, mcache.Env{Redis: clients})
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })

	ctx := testCtx(t)
	t1, t2 := mtenant.WithID(ctx, "t1"), mtenant.WithID(ctx, "t2")
	pages, tn := m.MustBin("pages"), m.MustBin("tn")
	require.NoError(t, pages.Set(ctx, "k", []byte("v"), 0))
	require.NoError(t, tn.Set(t1, "k", []byte("v1"), 0))
	require.NoError(t, tn.Set(t2, "k", []byte("v2"), 0))
	require.ErrorIs(t, tn.Set(ctx, "k", []byte("v"), 0), mcache.ErrNoTenant)

	p := prefix + ":"
	assert.Equal(t, []string{p + "pages:k", p + "tn:t:t1:k", p + "tn:t:t2:k"}, scanKeys(t, ctx, rdb, p))
	ttl, err := rdb.PTTL(ctx, p+"pages:k").Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, time.Hour-time.Minute, "a ttl of 0 uses the bin default")
	assert.Equal(t, time.Duration(-1), rdb.PTTL(ctx, p+"tn:t:t1:k").Val(), "never expires when the bin default is 0")

	got, err := tn.Get(t2, "k")
	require.NoError(t, err)
	assert.Equal(t, "v2", string(got))

	require.NoError(t, tn.SetMultiTTL(t1, map[string][]byte{"m1": []byte("x"), "m2": []byte("y")}, 0))
	multi, err := tn.GetMulti(t1, "k", "m1", "m2", "missing")
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"k": []byte("v1"), "m1": []byte("x"), "m2": []byte("y")}, multi)
	multi, err = tn.GetMulti(t2, "m1", "m2")
	require.NoError(t, err)
	assert.Empty(t, multi, "t2 cannot see t1's keys")
	require.NoError(t, tn.Delete(t1, "m1", "m2"))

	require.NoError(t, tn.DeleteAll(t1))
	assert.Equal(t, []string{p + "pages:k", p + "tn:t:t2:k"}, scanKeys(t, ctx, rdb, p), "deletes only the current tenant")
	require.NoError(t, pages.DeleteAll(ctx))
	assert.Equal(t, []string{p + "tn:t:t2:k"}, scanKeys(t, ctx, rdb, p), "deletes only this bin")

	calls := 0
	for range 2 {
		v, err := mcache.Remember(t2, tn, "user", 0, func(context.Context) (string, error) {
			calls++
			return "alice", nil
		})
		require.NoError(t, err)
		assert.Equal(t, "alice", v)
	}
	assert.Equal(t, 1, calls, "the second call should hit the cache")
}
