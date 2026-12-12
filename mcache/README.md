# mcache

简体中文 | [English](README.en.md)

`mcache` 包照 Drupal 的 cache bin 管理缓存：每个 bin 单独配置驱动、默认过期时间和隔离范围，key 自动加前缀，bin 可以设为按租户隔离。

```go
import "github.com/qq1060656096/drugox/mcache"
```

驱动照 `database/sql` 的方式注册：本包不导入任何驱动，由应用空导入需要的驱动包。内置三个驱动：

| 驱动 | 包 | 用途 |
| --- | --- | --- |
| `memory` | `mcache/memory` | 进程内缓存，LRU 淘汰；适合单机部署、进程内热点数据和测试 |
| `redis` | `mcache/redis` | Redis 缓存，多实例共享 |
| `null` | `mcache/null` | 什么都不存，读永远没命中；用来关掉某个 bin |

## 特点

- **按 bin 配置**：每个 bin 单独选驱动、默认过期时间和隔离范围，换驱动只改配置，不改代码。
- **key 自动加前缀**：`<prefix>:<bin>:<key>`，多个 bin、多个应用共用一个 Redis 也不会冲突。
- **按租户隔离**：`scope: tenant` 的 bin 从 ctx 取租户 ID 拼进 key；ctx 里没有租户 ID 时直接返回 `ErrNoTenant`，不会悄悄读写全局 key。
- **防击穿**：`Remember` 合并进程内同一个 key 的并发计算，热点 key 过期的瞬间只有一个请求去查库。
- **批量一次往返**：`GetMulti`、`SetMulti` 一批 key 只需要一次往返；redis 驱动用 pipeline，集群模式下也不会报 `CROSSSLOT`。
- **配置错误一次报全**：所有 bin 的配置错误用 `errors.Join` 一次返回，每条都带配置路径。

## 快速开始

`config.yaml`：

```yaml
cache:
  prefix: myshop                 # 全局前缀，通常写应用名
  bins:
    default:
      driver: redis
      connection: default        # redis 驱动的参数：用哪个 Redis 客户端
      ttl: 1h                    # 默认过期时间；0 或不写表示不过期
    tenant_data:
      driver: redis
      connection: default
      scope: tenant              # 按租户隔离
      ttl: 10m
    local:
      driver: memory
      max_entries: 10000         # memory 驱动的参数：最多保存的条目数
      ttl: 1m
```

代码：

```go
import (
	"github.com/redis/go-redis/v9"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // 空导入即注册驱动
	_ "github.com/qq1060656096/drugox/mcache/null"
	_ "github.com/qq1060656096/drugox/mcache/redis"
	"github.com/qq1060656096/drugox/mconfig"
)

func newCache(src *mconfig.Source, rdb redis.UniversalClient) (*mcache.Manager, error) {
	var cfg mcache.Config
	if err := src.Decode("cache", &cfg); err != nil {
		return nil, err
	}
	// redis 驱动按配置里的 connection 名字取客户端；客户端由应用创建和关闭
	env := mcache.Env{
		Redis: func(name string) (redis.UniversalClient, error) {
			if name != "default" {
				return nil, fmt.Errorf("redis connection %q is not configured", name)
			}
			return rdb, nil
		},
	}
	return mcache.New(cfg, env) // New 会先校验配置
}
```

使用：

```go
m, err := newCache(src, rdb)
if err != nil {
	return err
}
defer m.Close()

c := m.MustBin("default") // 启动装配阶段取一次，之后复用；同一个名字每次返回同一个实例

// 先读缓存，没有再计算并写入；ttl 为 0 用 bin 的默认值（这里是 1h）
u, err := mcache.Remember(ctx, c, "user:1", 0, func(ctx context.Context) (User, error) {
	return loadUser(ctx, 1)
})

// 数据修改后删除缓存，下次读会重新计算
err = c.Delete(ctx, "user:1")
```

`Manager` 和它返回的 `Cache` 都可以并发使用。

## 配置

```go
type Config struct {
	Prefix string               `mapstructure:"prefix"`
	Bins   map[string]BinConfig `mapstructure:"bins"`
}

type BinConfig struct {
	Driver  string         `mapstructure:"driver"`
	Scope   string         `mapstructure:"scope"`
	TTL     time.Duration  `mapstructure:"ttl"`
	Options map[string]any `mapstructure:",remain"` // 其余的 key，交给驱动
}
```

| 字段 | 说明 |
| --- | --- |
| `prefix` | 全局 key 前缀，通常写应用名；为空时 key 里不带这一段。多个应用共用一个 Redis 时，每个应用要配置不同的 prefix |
| `bins.<名字>` | bin 名只能是小写字母、数字、下划线 |
| `bins.<名字>.driver` | 必填，驱动名，必须已经注册（即空导入了驱动包） |
| `bins.<名字>.scope` | `global`（默认）或 `tenant`，见[按租户隔离](#按租户隔离) |
| `bins.<名字>.ttl` | 默认过期时间，如 `30s`、`1h`；0 或不写表示不过期，不能为负 |
| `bins.<名字>.<其他>` | `driver`、`scope`、`ttl` 之外的 key 都是驱动自己的参数，见[驱动](#驱动)；驱动不认识的参数会让 `New` 报错 |

`Config.Validate` 校验 bin 名、`driver`、`scope` 和 `ttl`，所有错误一次返回，每条错误都带配置路径：

```text
cache.bins.Local: invalid bin name, only a-z, 0-9 and _ are allowed
cache.bins.default.driver: required
cache.bins.local.scope: invalid scope "user", must be global or tenant
cache.bins.orders.driver: mcache: unknown driver "memcache"
```

`New` 会先调用 `Validate`；`Config` 实现了 `mconfig.Validator`，也可以和其他组件的配置一起用 `mconfig.Validate` 校验，一次报出所有组件的错误。驱动参数在 `New` 创建 Store 时由驱动校验，错误里带 bin 名，如 `mcache: open bin default: connection is required`。某个 bin 创建失败时，`New` 会关闭已经创建的 Store 再返回。

## key 格式

```text
global：<prefix>:<bin>:<key>
tenant：<prefix>:<bin>:t:<租户ID>:<key>
```

例如 `prefix: myshop` 时，`default` bin 的 `user:1` 存成 `myshop:default:user:1`；`tenant_data` bin 在租户 `acme` 下的 `settings` 存成 `myshop:tenant_data:t:acme:settings`。

调用方只传自己的 key（如 `user:1`），前缀和租户 ID 由 bin 自动拼上；`GetMulti` 返回结果的 key 也是传入的 key，不带前缀。

## 读写

### 过期时间

所有带 ttl 的地方（`Set`、`SetMultiTTL`、`Item.TTL`、`SetJSON`、`Remember` 等）含义相同：

| ttl | 含义 |
| --- | --- |
| `0` | 使用 bin 的默认过期时间（bin 的 `ttl` 也是 0 时不过期） |
| 大于 0 | 按传入的时间过期 |
| 小于 0 | 不过期 |

### 单个 key

```go
if err := c.Set(ctx, "user:1", data, 10*time.Minute); err != nil {
	return err
}

b, err := c.Get(ctx, "user:1")
switch {
case errors.Is(err, mcache.ErrMiss):
	// 不存在或已过期
case err != nil:
	// Redis 连不上、ctx 里没有租户 ID 等
}

err = c.Delete(ctx, "user:1", "user:2") // 可以一次删多个，不存在的 key 忽略
```

### 批量

列表页一次读多个 key 用 `GetMulti`，没命中的算出来后用 `SetMulti` 或 `SetMultiTTL` 写回：

```go
keys := []string{"user:1", "user:2", "user:3"}
got, err := c.GetMulti(ctx, keys...) // 一次往返；没命中的 key 不在 got 里
if err != nil {
	return err
}

// 整批同一个过期时间
err = c.SetMultiTTL(ctx, map[string][]byte{"user:2": b2, "user:3": b3}, time.Hour)

// 每项单独的过期时间
err = c.SetMulti(ctx, map[string]mcache.Item{
	"user:2": {Value: b2, TTL: time.Hour},
	"user:3": {Value: b3, TTL: 0}, // 0 用 bin 的默认值
})
```

- `GetMulti` 全部没命中时返回空 map，不返回 `ErrMiss`；`err` 为 nil 时结果不为 nil，可以直接往里添加。
- `SetMulti`、`SetMultiTTL` 不保证原子：出错时可能已经写入了一部分。
- 驱动不分批，一批的 key 数量由调用方控制，建议几百个以内。

### 清空 bin

```go
err := c.DeleteAll(ctx)
```

删除这个 bin 的全部 key；按租户隔离的 bin 只删除当前租户的 key。要让一批 key 一起失效时，把它们放进单独的 bin 再用 `DeleteAll`。

redis 驱动的 `DeleteAll` 用 `SCAN` 遍历整个 Redis 节点，耗时取决于 Redis 里 key 的总数，不要放在请求路径上频繁调用，见 [redis](#redis)。

### JSON

存取结构体用 JSON 辅助函数，名字是对应的 `Cache` 方法名加 `JSON`：

| 函数 | 对应方法 | 说明 |
| --- | --- | --- |
| `GetJSON[T](ctx, c, key)` | `Get` | 不存在时返回 `ErrMiss`，解码失败返回错误 |
| `SetJSON(ctx, c, key, v, ttl)` | `Set` | |
| `GetMultiJSON[T](ctx, c, keys...)` | `GetMulti` | 解码不了的值（比如 `T` 的结构改了）当作没命中，不在结果里 |
| `SetMultiJSON[T](ctx, c, items)` | `SetMulti` | `items` 是 `map[string]JSONItem[T]`，每项单独的过期时间 |
| `SetMultiTTLJSON[T](ctx, c, items, ttl)` | `SetMultiTTL` | 整批同一个过期时间 |

批量写入时任何一项编码失败，一项都不写。

```go
keys := []string{"user:1", "user:2", "user:3"}
got, err := mcache.GetMultiJSON[User](ctx, c, keys...) // 没命中的 key 不在 got 里
if err != nil {
	return err
}
missed := loadMissing(ctx, keys, got)                  // 查库补上没命中的，返回 map[string]User
err = mcache.SetMultiTTLJSON(ctx, c, missed, time.Hour) // 写回缓存，整批同一个过期时间
```

## Remember

`Remember` 先读缓存，没有就调用 `fn` 并写入缓存，值用 JSON 编码：

```go
u, err := mcache.Remember(ctx, c, "user:1", time.Hour, func(ctx context.Context) (User, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second) // fn 收到的 ctx 不随调用方取消，自己设超时
	defer cancel()
	return loadUser(ctx, 1)
})
```

| 情况 | 结果 |
| --- | --- |
| 命中 | 直接返回缓存里的值，不调用 `fn` |
| 没有（`ErrMiss`），或缓存里的值解码不了 | 调用 `fn`，写入缓存后返回 |
| `fn` 出错 | 返回错误，不写缓存 |
| 读缓存出错（`ErrMiss` 以外，如 `ErrNoTenant`、Redis 连不上） | 返回错误，不调用 `fn` |
| `fn` 的结果编码不了（如 `NaN`） | 返回零值和错误 |
| 写缓存失败 | 返回 `fn` 的结果和写入的错误 |
| `fn` panic | 转成错误返回给所有在等的调用方，进程不会崩溃 |

返回值总是从 JSON 解码出来的，命中和没命中时一样：`json:"-"` 的字段和未导出的字段是零值。

### 防击穿

同一个 bin 里完整 key（含租户 ID）相同的并发调用，没有命中时同一时刻只执行一次 `fn` 和写缓存，其他调用等它的结果，各自解码，不共用同一个值。

- 只在进程内合并：多个实例各自最多执行一次 `fn`。
- `fn` 收到的 ctx 是 `context.WithoutCancel(ctx)`：租户 ID 等值还在，但不随调用方取消，以免第一个调用方断开时其他调用方一起失败。所以 `fn` 里查数据库等要自己设超时。
- 调用方自己的 ctx 结束时 `Remember` 立即返回 `ctx.Err()`，`fn` 继续执行并写缓存。
- `c` 不是 `Manager.Bin` 返回的 bin（比如测试里自己实现的 `Cache`）时不合并，`fn` 直接用调用方的 ctx 执行。

## 按租户隔离

`scope: tenant` 的 bin 用 `mtenant.IDFromContext` 从 ctx 取租户 ID 拼进 key，不同租户的数据互不可见。租户 ID 通常由 `mtenant.Middleware` 在请求链路里放进 ctx。

```go
c := m.MustBin("tenant_data")

acme := mtenant.WithID(ctx, "acme") // 请求链路里由 tenant 中间件放进 ctx；这里手动放
_ = c.Set(acme, "settings", []byte("acme settings"), 0)

globex := mtenant.WithID(ctx, "globex")
_, err := c.Get(globex, "settings") // 同一个 key，别的租户看不到
errors.Is(err, mcache.ErrMiss)       // true

_, err = c.Get(context.Background(), "settings") // ctx 里没有租户 ID
errors.Is(err, mcache.ErrNoTenant)                // true
```

- ctx 里没有租户 ID 时，`Cache` 的所有方法（包括 `Remember`）都直接返回 `ErrNoTenant`，不会读写全局 key。
- 租户 ID 必须通过 `mtenant.ValidID` 校验（1~64 个字符，只能是 `A-Z`、`a-z`、`0-9`、`_`、`-`），否则返回错误，避免租户 `a` 的 `DeleteAll` 删到租户 `a:b` 的 key。
- `DeleteAll` 只删除当前租户的 key。
- `global` 范围的 bin 不看 ctx 里的租户 ID，所有租户共用。

## 驱动

| 驱动 | 参数 | 说明 |
| --- | --- | --- |
| `memory` | `max_entries` | 最多保存的条目数，超过时淘汰最久没用的；0 或不写表示不限 |
| `redis` | `connection` | 必填，用哪个 Redis 客户端，通过 `Env.Redis` 按名字取 |
| `null` | 无 | 写任何参数都报错 |

### memory

```go
import _ "github.com/qq1060656096/drugox/mcache/memory"
```

- 数据只在当前进程里，多个实例之间不共享。多实例部署时 `Delete`、`DeleteAll` 也只删除当前进程里的数据，其他实例里同一个 key 的旧值还在，直到过期或被淘汰；修改数据后要所有实例立即看到的，用 redis 驱动。
- 过期的条目不会被后台清理：读到时发现过期才删除，或者被 LRU 淘汰。不设置 `max_entries` 时，写入后再也不读的条目会一直占着内存，**生产环境建议设置 `max_entries`**。
- 写入和读出时都会复制值，调用方之后修改自己的切片不会影响缓存里的数据。
- `DeleteAll` 需要遍历全部条目。

不经过 `Manager` 也可以直接用：`memory.New(maxEntries)` 返回实现了 `mcache.Store` 的 `*memory.Store`，`Len()` 返回当前条目数（包括已经过期但还没删除的）。

### redis

```go
import _ "github.com/qq1060656096/drugox/mcache/redis"
```

- 客户端由应用创建和管理，通过 `mcache.Env.Redis` 按名字传入，多个 bin 可以共用一个客户端；`Manager.Close` 不会关闭客户端。
- 没有传 `Env.Redis`、`connection` 没写，或者 `Env.Redis` 返回错误时，`New` 报错。
- `GetMulti`、`SetMulti`、`Delete` 用 pipeline 逐个 key 发送 `GET`、`SET`、`UNLINK`：一批只需要一次往返，集群模式下也不会因为 key 分布在不同 slot 而报 `CROSSSLOT`。
- `DeleteAll` 用 `SCAN` + `UNLINK` 分批删除，不用 `KEYS`，不会长时间阻塞 Redis；集群模式下对每个主节点分别执行。`SCAN` 要遍历整个节点的 key，耗时取决于 Redis 里 key 的总数，而不是这个 bin 的 key 数。

### null

```go
import _ "github.com/qq1060656096/drugox/mcache/null"
```

开发或排查问题时想关掉某个 bin，只改配置，不改代码：

```yaml
cache:
  bins:
    default:
      driver: null   # 原来的驱动参数（如 connection）要一起删掉，null 驱动不接受任何参数
```

这样的 bin 上 `Remember` 每次都会调用 `fn`。按租户隔离的 bin 换成 null 驱动后，ctx 里仍然必须有租户 ID，因为这个检查在 bin 里，和驱动无关。

## 编写驱动

驱动实现 `Store`，写一个 `Factory`，在驱动包的 `init()` 里用 `Register` 注册：

```go
type Store interface {
	Get(ctx context.Context, key string) ([]byte, error)
	GetMulti(ctx context.Context, keys ...string) (map[string][]byte, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	SetMulti(ctx context.Context, items map[string]Item) error
	Delete(ctx context.Context, keys ...string) error
	DeletePrefix(ctx context.Context, prefix string) error
	Close() error
}

type Factory func(options map[string]any, env Env) (Store, error)
```

`Store` 的约定：

- 只处理完整 key，不关心前缀和租户；必须可以并发使用。
- `Set` 的 `ttl`、`SetMulti` 每项的 `TTL` 小于等于 0 表示不过期（bin 已经把 0 换算成默认值）。
- key 不存在或已过期时 `Get` 返回 `ErrMiss`；`GetMulti` 只返回命中的 key，全部没命中也不返回 `ErrMiss`，出错时不返回部分结果。
- `DeletePrefix` 删除以 `prefix` 开头的所有 key（`DeleteAll` 用它）。
- 批量方法能一次往返就一次往返。
- `Close` 只释放驱动自己创建的资源，不关闭从 `Env` 取到的共享客户端。

示例：

```go
package mycache

import (
	"errors"

	"github.com/qq1060656096/drugox/mcache"
)

type options struct {
	Addr string `mapstructure:"addr"`
}

func init() {
	mcache.Register("mycache", func(opts map[string]any, env mcache.Env) (mcache.Store, error) {
		var o options
		if err := mcache.DecodeOptions(opts, &o); err != nil {
			return nil, err
		}
		if o.Addr == "" {
			return nil, errors.New("addr is required")
		}
		return newStore(o.Addr)
	})
}
```

- `DecodeOptions` 把 bin 的驱动参数解码到结构体：未知参数报错；字符串会自动转换成目标类型（配置里 `${VAR}` 展开后都是字符串）；`time.Duration` 字段支持 `"30s"` 这样的写法；参数里没有的字段保持原值，可以先填好默认值再解码。
- 需要 Redis 客户端时用 `env.Redis` 按名字取，不要自己创建连接。
- `Factory` 返回的错误不需要带包名和 bin 名，`New` 会统一加上，如 `mcache: open bin default: addr is required`。
- 名字重复或 `Factory` 为 nil 时 `Register` 会 panic，同 `database/sql.Register`。`Drivers()` 返回已注册的驱动名。

## 和 Drupal 的对应关系

| Drupal | drugox |
| --- | --- |
| cache bin（`cache.default`、`cache.render`） | `cache.bins.<名字>`，`Manager.Bin(name)` |
| `CacheBackendInterface` | `Cache` |
| `get()` | `Cache.Get`，没有时返回 `ErrMiss` |
| `getMultiple()` | `Cache.GetMulti`，没命中的 key 不在结果里 |
| `set()` | `Cache.Set`，ttl 为 0 时用 bin 的默认值 |
| `setMultiple()` | `Cache.SetMulti`（每项单独过期时间）、`Cache.SetMultiTTL`（整批一个） |
| `delete()`、`deleteMultiple()` | `Cache.Delete(ctx, keys...)` |
| `deleteAll()` | `Cache.DeleteAll` |
| `NullBackend` | null 驱动 |
| `settings.php` 里给 bin 指定后端 | 配置里给 bin 写 `driver` |

下面这些不做：

| 不做 | 原因和替代办法 |
| --- | --- |
| cache tags | 要额外保存每个 tag 的失效计数，每次读都要多查一次，主要服务于 Drupal 的实体和渲染缓存。要成批失效时，把这批 key 放进单独的 bin 用 `DeleteAll`，或者设较短的 ttl |
| `invalidate()` 和 `get()` 的 `$allow_invalid` | 要给每个值加一层元数据，存储格式会变；它主要用来防击穿，`Remember` 已经合并了并发请求 |
| 多级缓存（`ChainedFastBackend`、`BackendChain`） | memory bin 在多实例之间不一致，见 [memory](#memory) |
| `garbageCollection()`、`removeBin()` | Redis 有原生过期；memory 驱动读到过期就删，还有 LRU 淘汰 |
| cache contexts、`VariationCache` | 服务于渲染缓存；按租户隔离用 `scope: tenant` |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrMiss` | key 不存在或已过期（`Get`、`GetJSON`） |
| `ErrNoTenant` | 按租户隔离的 bin，ctx 里没有租户 ID |
| `ErrBinNotFound` | `Manager.Bin` 取的 bin 没有配置 |
| `ErrUnknownDriver` | bin 的驱动没有注册，通常是忘了空导入驱动包 |

都可能被包装后返回，用 `errors.Is` 判断：

```go
c, err := m.Bin("orders")
if errors.Is(err, mcache.ErrBinNotFound) {
	// 配置里没有 orders 这个 bin
}
```

本包返回的其他错误都以 `mcache:` 开头，如租户 ID 不合法时的 `mcache: invalid tenant id "a:b"`、JSON 解码失败时的 `mcache: decode "user:1": ...`。驱动的网络错误（如 Redis 连不上）原样返回。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `New(cfg, env) (*Manager, error)` | 校验配置，按 bin 名的顺序用各自的驱动创建 Store |
| `(Config).Validate() error` | 校验配置，所有错误一次返回 |
| `(*Manager).Bin(name) (Cache, error)` | 返回 bin，同一个名字每次返回同一个实例；没有配置时返回 `ErrBinNotFound` |
| `(*Manager).MustBin(name) Cache` | 同 `Bin`，出错时 panic，只在启动装配阶段使用 |
| `(*Manager).Close() error` | 按创建的相反顺序关闭所有 Store，多次调用安全 |
| `Cache` | `Get`、`GetMulti`、`Set`、`SetMulti`、`SetMultiTTL`、`Delete`、`DeleteAll` |
| `Item` | 批量写入的一项：`Value`、`TTL` |
| `GetJSON`、`SetJSON`、`GetMultiJSON`、`SetMultiJSON`、`SetMultiTTLJSON` | JSON 辅助函数，见 [JSON](#json) |
| `JSONItem[T]` | `SetMultiJSON` 写入的一项：`Value`、`TTL` |
| `Remember(ctx, c, key, ttl, fn) (T, error)` | 先读缓存，没有就调用 `fn` 并写入，合并并发调用 |
| `ScopeGlobal`、`ScopeTenant` | bin 的隔离范围，即配置里的 `global`、`tenant` |
| `Register(name, f)` | 注册驱动，在驱动包的 `init()` 里调用 |
| `Drivers() []string` | 排好序的已注册驱动名 |
| `DecodeOptions(options, out) error` | 把 bin 的驱动参数解码到结构体，给驱动的 `Factory` 使用 |
| `Store`、`Factory`、`Env` | 编写驱动用，见[编写驱动](#编写驱动) |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mcache
```

## 测试

```bash
go test ./cache/...
```

`example_test.go` 里的示例（`ExampleRemember`、`ExampleGetMultiJSON`、`ExampleCache_tenantScope`）会作为测试运行，输出和文档保持一致。

业务代码的单元测试里可以直接配一个 memory 驱动的 bin，不需要 Redis：

```go
m, err := mcache.New(mcache.Config{
	Bins: map[string]mcache.BinConfig{"default": {Driver: "memory"}},
}, mcache.Env{})
```

redis 驱动的集成测试需要一个真实的 Redis，没有设置 `DRUGOX_TEST_REDIS_ADDR` 时会被跳过：

```bash
DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 go test -tags integration ./cache/...
```

集成测试的 key 都带随机前缀 `drugox_test_cache_`，测试结束后会删除。
