// Package redis 是 mcache 包的 Redis 驱动，在 init() 里以 redis 为名注册。
//
// 应用空导入本包后，bin 配置里就可以写 driver: redis：
//
//	import _ "github.com/qq1060656096/drugox/mcache/redis"
//
//	cache:
//	  bins:
//	    default:
//	      driver: redis
//	      connection: default   # 必填：用 redis 配置里的哪个客户端，通过 mcache.Env.Redis 取得
//
// 客户端由应用创建和管理，通过 mcache.Env.Redis 按名字传入，多个 bin 可以共用一个客户端；关闭 Store 不会关闭客户端。
//
// GetMulti、SetMulti 和删除一样用 pipeline 逐个 key 发送 GET、SET、UNLINK：一批只需要一次往返，
// 集群模式下也不会因为 key 分布在不同 slot 而报 CROSSSLOT（MGET、MSET、多 key 的 UNLINK
// 要求所有 key 在同一个 slot，MSET 也不能设置过期时间）。驱动不分批，一批几百个 key 以内由调用方控制。
//
// DeleteAll（DeletePrefix）用 SCAN + UNLINK 分批删除，不用 KEYS，不会长时间阻塞 Redis；
// 集群模式下对每个主节点分别执行。SCAN 要遍历整个节点的 key，耗时取决于 Redis 里 key 的总数，
// 而不是这个 bin 的 key 数：多个应用或大量租户共用一个 Redis 时 DeleteAll 会比较慢，
// 不要放在请求路径上频繁调用。
package redis

import (
	"context"
	"errors"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/qq1060656096/drugox/mcache"
)

// Name 是本驱动注册的名字。
const Name = "redis"

// scanCount 是 DeletePrefix 每次 SCAN 的 COUNT 提示值，每批删除的 key 数量大致不超过它。
const scanCount = 1000

func init() {
	mcache.Register(Name, factory)
}

// options 是 redis 驱动的参数。
type options struct {
	// Connection 是使用的 Redis 客户端名，必填。
	Connection string `mapstructure:"connection"`
}

// factory 按 bin 的驱动参数，通过 env.Redis 取得客户端并创建 Store。
func factory(opts map[string]any, env mcache.Env) (mcache.Store, error) {
	var o options
	if err := mcache.DecodeOptions(opts, &o); err != nil {
		return nil, err
	}
	if o.Connection == "" {
		return nil, errors.New("connection is required")
	}
	if env.Redis == nil {
		return nil, errors.New("redis is not configured")
	}
	c, err := env.Redis(o.Connection)
	if err != nil {
		return nil, err
	}
	return New(c), nil
}

// Store 是基于 Redis 的缓存存储，实现 mcache.Store，可以并发使用。
type Store struct {
	client goredis.UniversalClient
}

var _ mcache.Store = (*Store)(nil)

// New 用 client 创建 Store。client 由调用方管理，Store.Close 不会关闭它。
func New(client goredis.UniversalClient) *Store {
	return &Store{client: client}
}

// Get 返回 key 的值，不存在或已过期时返回 mcache.ErrMiss。
func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	b, err := s.client.Get(ctx, key).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil, mcache.ErrMiss
	}
	return b, err
}

// GetMulti 用一个 pipeline 读取 keys，返回存在的值，没命中的 key 不在结果里。
func (s *Store) GetMulti(ctx context.Context, keys ...string) (map[string][]byte, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	cmds := make([]*goredis.StringCmd, len(keys))
	_, err := s.client.Pipelined(ctx, func(p goredis.Pipeliner) error {
		for i, k := range keys {
			cmds[i] = p.Get(ctx, k)
		}
		return nil
	})
	// Pipelined 返回第一个出错命令的错误，key 不存在（goredis.Nil）也算，所以逐个检查
	if err != nil && !errors.Is(err, goredis.Nil) {
		return nil, err
	}
	out := make(map[string][]byte, len(keys))
	for i, cmd := range cmds {
		b, err := cmd.Bytes()
		switch {
		case err == nil:
			out[keys[i]] = b
		case errors.Is(err, goredis.Nil):
		default:
			return nil, err
		}
	}
	return out, nil
}

// Set 写入 key 的值，ttl 小于等于 0 表示不过期。
func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if ttl < 0 {
		ttl = 0 // go-redis 里 -1 是 KEEPTTL（保留原来的过期时间），这里要的是不过期
	}
	return s.client.Set(ctx, key, value, ttl).Err()
}

// SetMulti 用一个 pipeline 写入 items，每项的 TTL 小于等于 0 表示不过期。
func (s *Store) SetMulti(ctx context.Context, items map[string]mcache.Item) error {
	if len(items) == 0 {
		return nil
	}
	_, err := s.client.Pipelined(ctx, func(p goredis.Pipeliner) error {
		for k, it := range items {
			p.Set(ctx, k, it.Value, max(it.TTL, 0)) // 同 Set：go-redis 里 -1 是 KEEPTTL
		}
		return nil
	})
	return err
}

// Delete 删除 keys，不存在的 key 忽略。
func (s *Store) Delete(ctx context.Context, keys ...string) error {
	return unlink(ctx, s.client, keys)
}

// DeletePrefix 用 SCAN + UNLINK 分批删除所有以 prefix 开头的 key，集群模式下对每个主节点分别执行。
// prefix 为空时返回错误，避免误删整个库。
func (s *Store) DeletePrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errors.New("mcache/redis: empty prefix")
	}
	match := globEscaper.Replace(prefix) + "*"
	if cc, ok := s.client.(*goredis.ClusterClient); ok {
		return cc.ForEachMaster(ctx, func(ctx context.Context, c *goredis.Client) error {
			return deleteMatch(ctx, c, match)
		})
	}
	return deleteMatch(ctx, s.client, match)
}

// Close 什么也不做：客户端由应用管理，多个 bin 可能共用。
func (s *Store) Close() error {
	return nil
}

// globEscaper 转义 Redis 匹配模式里的特殊字符，让前缀按字面匹配。
var globEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`)

// deleteMatch 在一个节点上用 SCAN 按 match 分批找出 key 并删除，直到游标回到 0。
func deleteMatch(ctx context.Context, c goredis.Cmdable, match string) error {
	var cursor uint64
	for {
		keys, next, err := c.Scan(ctx, cursor, match, scanCount).Result()
		if err != nil {
			return err
		}
		if err := unlink(ctx, c, keys); err != nil {
			return err
		}
		if next == 0 {
			return nil
		}
		cursor = next
	}
}

// unlink 用一个 pipeline 逐个 UNLINK keys：一批只需要一次往返，集群模式下也不会因为
// key 分布在不同 slot 而报 CROSSSLOT。keys 为空时什么也不做。
func unlink(ctx context.Context, c goredis.Cmdable, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := c.Pipelined(ctx, func(p goredis.Pipeliner) error {
		for _, k := range keys {
			p.Unlink(ctx, k)
		}
		return nil
	})
	return err
}
