package mcache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/mtenant"
)

var (
	// ErrMiss 表示 key 不存在或已过期。
	ErrMiss = errors.New("mcache: miss")
	// ErrNoTenant 表示按租户隔离的 bin 在 ctx 里取不到租户 ID。
	ErrNoTenant = errors.New("mcache: tenant id not in context")
)

// bin 的隔离范围，写在配置的 scope 里。
const (
	// ScopeGlobal 表示整个应用共用一份缓存，key 是 <prefix>:<bin>:<key>，是默认值。
	ScopeGlobal = "global"
	// ScopeTenant 表示按租户隔离，key 是 <prefix>:<bin>:t:<租户ID>:<key>。
	ScopeTenant = "tenant"
)

// Cache 是一个缓存 bin，对应 Drupal 的 CacheBackendInterface，可以并发使用。
// key 会自动加上前缀；按租户隔离的 bin 还会带上 ctx 里的租户 ID，ctx 里没有租户 ID 时返回 ErrNoTenant。
type Cache interface {
	// Get 返回 key 的值，不存在或已过期时返回 ErrMiss。
	Get(ctx context.Context, key string) ([]byte, error)
	// GetMulti 返回 keys 里命中的值，结果的 key 是传入的 key（不带前缀）；没命中的不在结果里，
	// 全部没命中时返回空 map，不返回 ErrMiss。err 为 nil 时结果不为 nil，可以直接往里添加。
	GetMulti(ctx context.Context, keys ...string) (map[string][]byte, error)
	// Set 写入 key 的值。ttl 为 0 时使用 bin 的默认过期时间，小于 0 表示不过期。
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// SetMulti 写入 items 里的所有 key，每项单独设置过期时间，Item.TTL 的含义同 Set 的 ttl。
	// 不保证原子：出错时可能已经写入了一部分。
	SetMulti(ctx context.Context, items map[string]Item) error
	// SetMultiTTL 写入 items 里的所有 key，过期时间都是 ttl，含义同 Set 的 ttl。
	// 不保证原子：出错时可能已经写入了一部分。
	SetMultiTTL(ctx context.Context, items map[string][]byte, ttl time.Duration) error
	// Delete 删除 keys，不存在的 key 忽略。
	Delete(ctx context.Context, keys ...string) error
	// DeleteAll 删除这个 bin 的全部 key；按租户隔离的 bin 只删除当前租户的 key。
	DeleteAll(ctx context.Context) error
}

// Item 是批量写入的一项：值和过期时间。
//
// 传给 Cache.SetMulti 时 TTL 的含义同 Cache.Set 的 ttl：0 用 bin 的默认值，小于 0 表示不过期。
// 驱动的 Store.SetMulti 收到的 TTL 已经换算好：小于等于 0 表示不过期。
type Item struct {
	Value []byte
	TTL   time.Duration
}

// bin 实现 Cache：拼完整 key、取租户 ID、补默认过期时间后交给 Store。
type bin struct {
	prefix string        // <prefix>:<bin>:，prefix 为空时是 <bin>:
	tenant bool          // 是否按租户隔离
	ttl    time.Duration // 默认过期时间，0 表示不过期
	store  Store
	flight group // 合并 Remember 里同一个完整 key 的并发计算
}

var _ Cache = (*bin)(nil)

// newBin 创建名为 name 的 bin，prefix 是全局前缀。
func newBin(prefix, name string, bc BinConfig, s Store) *bin {
	p := name + ":"
	if prefix != "" {
		p = prefix + ":" + p
	}
	return &bin{prefix: p, tenant: bc.Scope == ScopeTenant, ttl: bc.TTL, store: s}
}

// keyPrefix 返回 ctx 下这个 bin 的 key 前缀：global 是 <prefix>:<bin>:，
// tenant 是 <prefix>:<bin>:t:<租户ID>:。
//
// 租户 ID 必须通过 mtenant.ValidID 校验（不含 :），否则租户 a 的 DeleteAll 可能删到租户 a:b 的 key。
func (b *bin) keyPrefix(ctx context.Context) (string, error) {
	if !b.tenant {
		return b.prefix, nil
	}
	id, ok := mtenant.IDFromContext(ctx)
	if !ok {
		return "", ErrNoTenant
	}
	if !mtenant.ValidID(id) {
		return "", fmt.Errorf("mcache: invalid tenant id %q", id)
	}
	return b.prefix + "t:" + id + ":", nil
}

// storeTTL 把 Cache 的 ttl 换算成 Store 的 ttl：0 用 bin 的默认值，小于 0 换成 0（Store 约定 0 表示不过期）。
func (b *bin) storeTTL(ttl time.Duration) time.Duration {
	switch {
	case ttl == 0:
		return b.ttl
	case ttl < 0:
		return 0
	}
	return ttl
}

// Get 实现 Cache.Get。
func (b *bin) Get(ctx context.Context, key string) ([]byte, error) {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return nil, err
	}
	return b.store.Get(ctx, p+key)
}

// GetMulti 实现 Cache.GetMulti。
func (b *bin) GetMulti(ctx context.Context, keys ...string) (map[string][]byte, error) {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = p + k
	}
	got, err := b.store.GetMulti(ctx, full...)
	if err != nil {
		return nil, err
	}
	for i, k := range keys {
		if v, ok := got[full[i]]; ok {
			out[k] = v
		}
	}
	return out, nil
}

// Set 实现 Cache.Set。
func (b *bin) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return err
	}
	return b.store.Set(ctx, p+key, value, b.storeTTL(ttl))
}

// SetMulti 实现 Cache.SetMulti。
func (b *bin) SetMulti(ctx context.Context, items map[string]Item) error {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	full := make(map[string]Item, len(items))
	for k, it := range items {
		full[p+k] = Item{Value: it.Value, TTL: b.storeTTL(it.TTL)}
	}
	return b.store.SetMulti(ctx, full)
}

// SetMultiTTL 实现 Cache.SetMultiTTL。
func (b *bin) SetMultiTTL(ctx context.Context, items map[string][]byte, ttl time.Duration) error {
	m := make(map[string]Item, len(items))
	for k, v := range items {
		m[k] = Item{Value: v, TTL: ttl}
	}
	return b.SetMulti(ctx, m)
}

// Delete 实现 Cache.Delete。
func (b *bin) Delete(ctx context.Context, keys ...string) error {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = p + k
	}
	return b.store.Delete(ctx, full...)
}

// DeleteAll 实现 Cache.DeleteAll。
func (b *bin) DeleteAll(ctx context.Context) error {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return err
	}
	return b.store.DeletePrefix(ctx, p)
}

// load 按完整 key（含租户 ID）合并并发的 fn 调用，给 Remember 用，规则见 group.do。
// fn 收到的 ctx 是 context.WithoutCancel(ctx)：保留租户 ID 等值，但不随发起调用的 ctx 取消。
func (b *bin) load(ctx context.Context, key string, fn func(ctx context.Context) ([]byte, error)) ([]byte, error) {
	p, err := b.keyPrefix(ctx)
	if err != nil {
		return nil, err
	}
	detached := context.WithoutCancel(ctx)
	return b.flight.do(ctx, p+key, func() ([]byte, error) { return fn(detached) })
}
