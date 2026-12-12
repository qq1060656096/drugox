package mcache_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mcache/memory"
)

// 测试用驱动。
const (
	// sharedDriver：参数 store 相同的 bin 共用同一个 memory.Store，模拟多个 bin 共用一个 Redis，
	// 测试可以直接用完整 key 检查 Store 里的数据。
	sharedDriver = "shared"
	// spyDriver：参数 fail_open 为 true 时创建失败；Store 关闭时把参数 id 记到 spyClosed，
	// 参数 fail_close 为 true 时 Close 返回错误，参数 fail_set 为 true 时 Set、SetMulti 返回 errSet，
	// 参数 fail_get 为 true 时 GetMulti 返回 errGet。
	spyDriver = "spy"
)

var (
	// errSet 是参数 fail_set 为 true 的 spy Store 写入时返回的错误。
	errSet = errors.New("set failed")
	// errGet 是参数 fail_get 为 true 的 spy Store 批量读取时返回的错误。
	errGet = errors.New("get failed")
)

var (
	sharedStores sync.Map // 参数 store → *memory.Store
	spyClosed    sync.Map // 参数 id → true，表示这个 Store 已经关闭
)

func init() {
	mcache.Register(sharedDriver, func(opts map[string]any, _ mcache.Env) (mcache.Store, error) {
		var o struct {
			Store string `mapstructure:"store"`
		}
		if err := mcache.DecodeOptions(opts, &o); err != nil {
			return nil, err
		}
		s, _ := sharedStores.LoadOrStore(o.Store, memory.New(0))
		return s.(*memory.Store), nil
	})
	mcache.Register(spyDriver, func(opts map[string]any, _ mcache.Env) (mcache.Store, error) {
		var o struct {
			ID        string `mapstructure:"id"`
			FailOpen  bool   `mapstructure:"fail_open"`
			FailClose bool   `mapstructure:"fail_close"`
			FailSet   bool   `mapstructure:"fail_set"`
			FailGet   bool   `mapstructure:"fail_get"`
		}
		if err := mcache.DecodeOptions(opts, &o); err != nil {
			return nil, err
		}
		if o.FailOpen {
			return nil, errors.New("open failed")
		}
		return &spyStore{Store: memory.New(0), id: o.ID, failClose: o.FailClose, failSet: o.FailSet, failGet: o.FailGet}, nil
	})
}

// spyStore 在 Close 时记录自己已经关闭，可以让写入和批量读取失败。
type spyStore struct {
	*memory.Store
	id        string
	failClose bool
	failSet   bool
	failGet   bool
}

func (s *spyStore) GetMulti(ctx context.Context, keys ...string) (map[string][]byte, error) {
	if s.failGet {
		return nil, errGet
	}
	return s.Store.GetMulti(ctx, keys...)
}

func (s *spyStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if s.failSet {
		return errSet
	}
	return s.Store.Set(ctx, key, value, ttl)
}

func (s *spyStore) SetMulti(ctx context.Context, items map[string]mcache.Item) error {
	if s.failSet {
		return errSet
	}
	return s.Store.SetMulti(ctx, items)
}

func (s *spyStore) Close() error {
	spyClosed.Store(s.id, true)
	if s.failClose {
		return errors.New("close failed")
	}
	return nil
}

// sharedBin 返回使用 shared 驱动的 bin 配置，同一个测试里的 bin 共用一个 Store。
func sharedBin(t *testing.T, scope string) mcache.BinConfig {
	return mcache.BinConfig{Driver: sharedDriver, Scope: scope, Options: map[string]any{"store": t.Name()}}
}

// newManager 创建 Manager，测试结束时关闭。
func newManager(t *testing.T, cfg mcache.Config) *mcache.Manager {
	t.Helper()
	m, err := mcache.New(cfg, mcache.Env{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// sharedStore 返回当前测试里 shared 驱动的 bin 共用的 Store。
func sharedStore(t *testing.T) *memory.Store {
	t.Helper()
	s, ok := sharedStores.Load(t.Name())
	require.True(t, ok, "no bin uses the shared driver")
	return s.(*memory.Store)
}
