package redis

import (
	"context"
	"errors"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
)

func TestGlobEscaper(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "myshop:default:", want: "myshop:default:"},
		{in: "a*b?c", want: `a\*b\?c`},
		{in: "[ab]", want: `\[ab\]`},
		{in: `a\b`, want: `a\\b`},
		{in: `x\*`, want: `x\\\*`},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			assert.Equal(t, tt.want, globEscaper.Replace(tt.in))
		})
	}
}

// TestDriver 验证通过 mcache.New 使用 redis 驱动时的参数校验和取客户端，不连接 Redis。
func TestDriver(t *testing.T) {
	client := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { _ = client.Close() })
	errNotFound := errors.New("client not found")
	clients := func(name string) (goredis.UniversalClient, error) {
		if name == "default" {
			return client, nil
		}
		return nil, errNotFound
	}

	tests := []struct {
		name    string
		options map[string]any
		env     mcache.Env
		wantIs  error
		wantErr string // 为空表示期望成功
	}{
		{name: "success", options: map[string]any{"connection": "default"}, env: mcache.Env{Redis: clients}},
		{name: "connection is required", env: mcache.Env{Redis: clients}, wantErr: "mcache: open bin default: connection is required"},
		{name: "Redis not configured", options: map[string]any{"connection": "default"}, wantErr: "mcache: open bin default: redis is not configured"},
		{
			name:    "client does not exist",
			options: map[string]any{"connection": "other"},
			env:     mcache.Env{Redis: clients},
			wantIs:  errNotFound,
			wantErr: "mcache: open bin default: client not found",
		},
		{
			name:    "unknown option",
			options: map[string]any{"connection": "default", "db": 1},
			env:     mcache.Env{Redis: clients},
			wantErr: "mcache: open bin default: decode options: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{
				"default": {Driver: Name, Options: tt.options},
			}}, tt.env)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				if tt.wantIs != nil {
					assert.ErrorIs(t, err, tt.wantIs)
				}
				return
			}
			require.NoError(t, err)
			assert.NoError(t, m.Close(), "closing the Store does not close the client")
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			assert.NotErrorIs(t, client.Ping(ctx).Err(), goredis.ErrClosed, "the client should not be closed")
		})
	}
}

// TestStoreNoNetwork 验证不需要访问 Redis 的分支。
func TestStoreNoNetwork(t *testing.T) {
	client := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { _ = client.Close() })
	s := New(client)
	ctx := context.Background()

	assert.EqualError(t, s.DeletePrefix(ctx, ""), "mcache/redis: empty prefix")
	assert.NoError(t, s.Delete(ctx), "does nothing when there are no keys")
	got, err := s.GetMulti(ctx)
	assert.NoError(t, err, "does nothing when there are no keys")
	assert.Empty(t, got)
	assert.NoError(t, s.SetMulti(ctx, nil), "does nothing when there are no items")
	assert.NoError(t, s.Close())
}
