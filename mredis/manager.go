package mredis

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/redis/go-redis/v9"
)

// ErrClientNotFound 表示没有配置这个客户端。
var ErrClientNotFound = errors.New("mredis: client not found")

// Manager 按名字管理 Redis 客户端，可以并发使用。
type Manager struct {
	clients map[string]redis.UniversalClient // 客户端名 → 客户端，New 之后不再变化
	names   []string                         // 排好序的客户端名，Ping、Close 按这个顺序

	closeOnce sync.Once
	closeErr  error
}

// New 校验配置，用 redis.NewUniversalClient 为每个客户端创建客户端。
// 创建客户端不会连接 Redis，需要在启动时检查连通性就调用 Ping。
func New(cfg Config) (*Manager, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		clients: make(map[string]redis.UniversalClient, len(cfg)),
		names:   slices.Sorted(maps.Keys(cfg)),
	}
	for _, name := range m.names {
		m.clients[name] = redis.NewUniversalClient(cfg[name].options())
	}
	return m, nil
}

// Client 返回名为 name 的客户端，没有配置时返回 ErrClientNotFound。
// 签名和 mcache.Env.Redis 一致，可以直接传给 mcache.New。
func (m *Manager) Client(name string) (redis.UniversalClient, error) {
	c, ok := m.clients[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrClientNotFound, name)
	}
	return c, nil
}

// MustClient 同 Client，出错时 panic，只在启动装配阶段使用。
func (m *Manager) MustClient(name string) redis.UniversalClient {
	c, err := m.Client(name)
	if err != nil {
		panic(err)
	}
	return c
}

// Ping 按名字顺序逐个 ping 所有客户端，所有错误用 errors.Join 合并返回。
func (m *Manager) Ping(ctx context.Context) error {
	var errs []error
	for _, name := range m.names {
		if err := m.clients[name].Ping(ctx).Err(); err != nil {
			errs = append(errs, fmt.Errorf("mredis: ping %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// Close 按名字倒序关闭所有客户端，多次调用安全，之后的调用返回第一次的结果。
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		var errs []error
		for _, name := range slices.Backward(m.names) {
			if err := m.clients[name].Close(); err != nil {
				errs = append(errs, fmt.Errorf("mredis: close %s: %w", name, err))
			}
		}
		m.closeErr = errors.Join(errs...)
	})
	return m.closeErr
}
