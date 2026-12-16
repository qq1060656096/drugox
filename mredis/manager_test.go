package mredis_test

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mredis"
)

func TestNewInvalidConfig(t *testing.T) {
	m, err := mredis.New(mredis.Config{"default": {}})
	require.EqualError(t, err, "redis.default.addrs: required")
	assert.Nil(t, m)
}

// TestNewClientMode 验证按配置选择单机、集群、哨兵客户端。
func TestNewClientMode(t *testing.T) {
	m := newManager(t, mredis.Config{
		"single":   {Addrs: []string{deadAddr}},
		"cluster":  {Addrs: []string{deadAddr, "127.0.0.1:2"}},
		"sentinel": {Addrs: []string{deadAddr}, MasterName: "mymaster"},
	})
	tests := []struct {
		name string
		want any
	}{
		{name: "single", want: &redis.Client{}},
		{name: "cluster", want: &redis.ClusterClient{}},
		{name: "sentinel", want: &redis.Client{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := m.Client(tt.name)
			require.NoError(t, err)
			assert.IsType(t, tt.want, c)
		})
	}
}

func TestManagerClient(t *testing.T) {
	m := newManager(t, mredis.Config{"default": {Addrs: []string{deadAddr}}})

	c, err := m.Client("default")
	require.NoError(t, err)
	assert.Same(t, c, m.MustClient("default"), "the same name should return the same client")

	_, err = m.Client("nope")
	require.ErrorIs(t, err, mredis.ErrClientNotFound)
	assert.EqualError(t, err, "mredis: client not found: nope")
	assert.PanicsWithError(t, "mredis: client not found: nope", func() { m.MustClient("nope") })
}

func TestManagerPingError(t *testing.T) {
	m := newManager(t, mredis.Config{"default": {Addrs: []string{deadAddr}, DialTimeout: 100 * time.Millisecond}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	assert.ErrorContains(t, m.Ping(ctx), "mredis: ping default: ")
}

func TestManagerPingDeadline(t *testing.T) {
	// 接受连接、读走请求但从不回复，模拟卡住的 Redis
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, conn) }()
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	m := newManager(t, mredis.Config{"default": {Addrs: []string{ln.Addr().String()}, ReadTimeout: 5 * time.Second}})
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = m.Ping(ctx)
	assert.ErrorContains(t, err, "mredis: ping default: ")
	assert.Less(t, time.Since(start), 2*time.Second, "ping returns at the context deadline, not after read_timeout")
}

func TestManagerClose(t *testing.T) {
	m, err := mredis.New(mredis.Config{"a": {Addrs: []string{deadAddr}}, "b": {Addrs: []string{deadAddr}}})
	require.NoError(t, err)
	require.NoError(t, m.Close())
	require.NoError(t, m.Close(), "calling Close more than once should be safe")

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, name := range []string{"a", "b"} {
		assert.ErrorIs(t, m.MustClient(name).Ping(ctx).Err(), redis.ErrClosed, name)
	}
}

// TestManagerCloseError 验证关闭客户端出错时按名字倒序合并所有错误，之后的调用返回第一次的结果。
func TestManagerCloseError(t *testing.T) {
	m, err := mredis.New(mredis.Config{
		"a": {Addrs: []string{deadAddr}},
		"b": {Addrs: []string{deadAddr}},
		"c": {Addrs: []string{deadAddr}},
	})
	require.NoError(t, err)
	// 先关闭 a 和 c，Manager 再关闭它们时 go-redis 返回 ErrClosed，b 正常关闭
	for _, name := range []string{"a", "c"} {
		require.NoError(t, m.MustClient(name).Close())
	}

	err = m.Close()
	require.ErrorIs(t, err, redis.ErrClosed)
	assert.EqualError(t, err, "mredis: close c: redis: client is closed\nmredis: close a: redis: client is closed")
	assert.Same(t, err, m.Close(), "later calls return the result of the first call")

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	assert.ErrorIs(t, m.MustClient("b").Ping(ctx).Err(), redis.ErrClosed, "the other clients are still closed")
}
