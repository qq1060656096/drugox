//go:build integration

package mredis_test

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mredis"
)

func TestIntegrationPing(t *testing.T) {
	addr := testutil.RedisAddr(t)
	m := newManager(t, mredis.Config{"default": {Addrs: []string{addr}, DialTimeout: 5 * time.Second}})

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	require.NoError(t, m.Ping(ctx))

	rdb := m.MustClient("default")
	key := "drugox_test_mredis_" + strings.ToLower(rand.Text())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rdb.Del(ctx, key).Err()
	})
	require.NoError(t, rdb.Set(ctx, key, "v", time.Minute).Err())
	got, err := rdb.Get(ctx, key).Result()
	require.NoError(t, err)
	assert.Equal(t, "v", got)
}

// TestIntegrationPingPartialFailure 验证一个客户端连不上时，Ping 只报告这个客户端。
func TestIntegrationPingPartialFailure(t *testing.T) {
	addr := testutil.RedisAddr(t)
	m := newManager(t, mredis.Config{
		"bad":  {Addrs: []string{deadAddr}, DialTimeout: 100 * time.Millisecond},
		"good": {Addrs: []string{addr}},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := m.Ping(ctx)
	require.ErrorContains(t, err, "mredis: ping bad: ")
	assert.NotContains(t, err.Error(), "ping good")
}
