package mcache

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/redis/go-redis/v9"

	"github.com/qq1060656096/drugox/internal/decodehook"
)

// Store 是驱动要实现的底层存储，只处理完整 key，不关心前缀和租户。实现必须可以并发使用。
type Store interface {
	// Get 返回 key 的值，不存在或已过期时返回 ErrMiss。
	Get(ctx context.Context, key string) ([]byte, error)
	// GetMulti 返回 keys 里存在且没过期的值，没命中的 key 不在结果里，全部没命中时可以返回 nil，
	// 不返回 ErrMiss。出错时返回错误，不返回部分结果。
	GetMulti(ctx context.Context, keys ...string) (map[string][]byte, error)
	// Set 写入 key 的值，ttl 小于等于 0 表示不过期。
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// SetMulti 写入 items 里的所有 key，每项的 TTL 小于等于 0 表示不过期。
	// 不要求原子：出错时可能已经写入了一部分。
	SetMulti(ctx context.Context, items map[string]Item) error
	// Delete 删除 keys，不存在的 key 忽略。
	Delete(ctx context.Context, keys ...string) error
	// DeletePrefix 删除所有以 prefix 开头的 key。
	DeletePrefix(ctx context.Context, prefix string) error
	// Close 释放驱动自己创建的资源，不关闭从 Env 取到的共享客户端。
	Close() error
}

// Env 是驱动创建 Store 时可以使用的共享资源，由 app 传入。
type Env struct {
	// Redis 按名字返回 Redis 客户端，由 app 传入；没有配置 Redis 时为 nil。
	Redis func(name string) (redis.UniversalClient, error)
}

// Factory 根据 bin 的驱动参数创建 Store。options 是 bin 配置里 driver、scope、ttl 之外的 key，
// 没有时为 nil，可以用 DecodeOptions 解码。
//
// 返回的错误不需要带包名和 bin 名，New 会统一加上。
type Factory func(options map[string]any, env Env) (Store, error)

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Factory)
)

// Register 以 name 注册驱动，通常在驱动包的 init() 里调用。
// 名字重复或 f 为 nil 时 panic，同 database/sql.Register。
func Register(name string, f Factory) {
	driversMu.Lock()
	defer driversMu.Unlock()
	if f == nil {
		panic("mcache: Register factory is nil")
	}
	if _, dup := drivers[name]; dup {
		panic("mcache: Register called twice for driver " + name)
	}
	drivers[name] = f
}

// Drivers 返回排好序的已注册驱动名。
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	return slices.Sorted(maps.Keys(drivers))
}

// lookupDriver 按名字查找驱动。
func lookupDriver(name string) (Factory, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	f, ok := drivers[name]
	return f, ok
}

// DecodeOptions 把 bin 的驱动参数解码到 out（结构体指针），给驱动的 Factory 使用。
// 未知参数报错；字符串会自动转换成目标类型（配置里 ${VAR} 展开后都是字符串），
// time.Duration 字段写成 "30s" 这样，没写单位的非 0 数字报错。参数里没有的字段保持原值，可以先在 out 里填好默认值。
func DecodeOptions(options map[string]any, out any) error {
	d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook:       decodehook.Duration(),
		ErrorUnused:      true,
		WeaklyTypedInput: true,
		Result:           out,
	})
	if err != nil {
		return err
	}
	if err := d.Decode(options); err != nil {
		return fmt.Errorf("decode options: %w", err)
	}
	return nil
}
