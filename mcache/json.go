package mcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// JSON 辅助函数的名字是对应的 Cache 方法名加 JSON：Get → GetJSON，SetMultiTTL → SetMultiTTLJSON。

// GetJSON 读取 key，把值按 JSON 解码成 T。不存在时返回 ErrMiss。
func GetJSON[T any](ctx context.Context, c Cache, key string) (T, error) {
	var zero T
	b, err := c.Get(ctx, key)
	if err != nil {
		return zero, err
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return zero, fmt.Errorf("mcache: decode %q: %w", key, err)
	}
	return v, nil
}

// SetJSON 把 v 编码成 JSON 写入 key，ttl 的含义同 Cache.Set。
func SetJSON(ctx context.Context, c Cache, key string, v any, ttl time.Duration) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("mcache: encode %q: %w", key, err)
	}
	return c.Set(ctx, key, b, ttl)
}

// GetMultiJSON 读取 keys，把命中的值按 JSON 解码成 T，结果同 Cache.GetMulti。
// 解码不了的值（比如字段的类型改了）当作没命中，不在结果里，和 Remember 一样；
// 调用方照常把没命中的重新计算、写回，就会覆盖掉旧数据。
// 加字段、改字段名时旧的值照样能解码，新字段是零值，这时要换 key。
func GetMultiJSON[T any](ctx context.Context, c Cache, keys ...string) (map[string]T, error) {
	raw, err := c.GetMulti(ctx, keys...)
	if err != nil {
		return nil, err
	}
	out := make(map[string]T, len(raw))
	for k, b := range raw {
		var v T
		if json.Unmarshal(b, &v) == nil {
			out[k] = v
		}
	}
	return out, nil
}

// JSONItem 是 SetMultiJSON 写入的一项：Value 编码成 JSON，TTL 的含义同 Cache.Set 的 ttl。
type JSONItem[T any] struct {
	Value T
	TTL   time.Duration
}

// SetMultiJSON 把每项的值编码成 JSON 后写入，每项单独设置过期时间，同 Cache.SetMulti。
// 任何一项编码失败时一项都不写。
func SetMultiJSON[T any](ctx context.Context, c Cache, items map[string]JSONItem[T]) error {
	raw := make(map[string]Item, len(items))
	for k, it := range items {
		b, err := json.Marshal(it.Value)
		if err != nil {
			return fmt.Errorf("mcache: encode %q: %w", k, err)
		}
		raw[k] = Item{Value: b, TTL: it.TTL}
	}
	return c.SetMulti(ctx, raw)
}

// SetMultiTTLJSON 把 items 的值编码成 JSON 后写入，过期时间都是 ttl，同 Cache.SetMultiTTL。
// 任何一项编码失败时一项都不写。
func SetMultiTTLJSON[T any](ctx context.Context, c Cache, items map[string]T, ttl time.Duration) error {
	raw := make(map[string][]byte, len(items))
	for k, v := range items {
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("mcache: encode %q: %w", k, err)
		}
		raw[k] = b
	}
	return c.SetMultiTTL(ctx, raw, ttl)
}

// Remember 先读缓存，没有就调用 fn 并写入缓存。值用 JSON 编码，ttl 的含义同 Cache.Set。
//
//   - 命中时直接返回缓存里的值，不调用 fn。
//   - 没有（ErrMiss），或者缓存里的值解码不了（比如字段的类型改了），就调用 fn，
//     把结果写入缓存后返回；fn 出错时直接返回错误，不写缓存。
//   - T 加了字段、改了字段名时，旧的值照样能解码，新字段是零值，这时要换 key。
//   - 读缓存出错（ErrMiss 以外的错误，如 ErrNoTenant、Redis 连不上）时直接返回错误，不调用 fn。
//   - fn 的结果编码不了（如 NaN）时返回零值和错误；写缓存失败时返回 fn 的结果和写入的错误。
//   - 返回值总是从 JSON 解码出来的，命中和没命中时一样：json:"-" 的字段和未导出的字段是零值。
//
// 防击穿：同一个 bin 里完整 key（含租户 ID）相同的并发调用，没有命中时同一时刻只执行一次 fn 和写缓存，
// 其他调用等它的结果，各自解码，不共用同一个值。只在进程内合并，多个实例各自最多执行一次。
//
// 合并时 fn 收到的 ctx 不随调用方取消（context.WithoutCancel，租户 ID 等值还在），
// 以免第一个调用方断开时其他调用方一起失败，所以 fn 里查数据库等要自己设超时；
// 调用方自己的 ctx 结束时 Remember 立即返回 ctx.Err()，fn 继续执行并写缓存。
// fn panic 时转成错误返回给所有在等的调用方。
//
// c 不是 Manager.Bin 返回的 bin（比如测试里自己实现的 Cache）时不合并，fn 直接用调用方的 ctx 执行。
func Remember[T any](ctx context.Context, c Cache, key string, ttl time.Duration, fn func(ctx context.Context) (T, error)) (T, error) {
	var zero T
	b, err := c.Get(ctx, key)
	switch {
	case err == nil:
		var v T
		if json.Unmarshal(b, &v) == nil {
			return v, nil
		}
		// 解码不了的旧数据当作没有命中，下面重新计算并覆盖
	case !errors.Is(err, ErrMiss):
		return zero, err
	}

	// compute 调用 fn、编码、写缓存。fn 或编码出错时返回 nil 和错误；
	// 只有写缓存失败时返回编码后的值和写入的错误。
	compute := func(ctx context.Context) ([]byte, error) {
		v, err := fn(ctx)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("mcache: encode %q: %w", key, err)
		}
		return b, c.Set(ctx, key, b, ttl)
	}
	if bn, ok := c.(*bin); ok {
		b, err = bn.load(ctx, key, compute)
	} else {
		b, err = compute(ctx)
	}
	if b == nil {
		return zero, err
	}
	var v T
	if derr := json.Unmarshal(b, &v); derr != nil {
		return zero, errors.Join(fmt.Errorf("mcache: decode %q: %w", key, derr), err)
	}
	return v, err
}
