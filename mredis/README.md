# mredis

简体中文 | [English](README.en.md)

`mredis` 包按名字管理多个 [go-redis](https://github.com/redis/go-redis) 客户端：配置里每个名字对应一个 `redis.UniversalClient`，一个地址是单机，多个地址是集群，配了 `master_name` 是哨兵。缓存、分布式锁、队列等需要 Redis 的地方都从这里取客户端，同一个名字始终是同一个客户端，共用一个连接池。

```go
import "github.com/qq1060656096/drugox/mredis"
```

| 名称 | 用途 | Drupal（redis 模块） |
| --- | --- | --- |
| `New(cfg)` | 校验配置，为每个名字创建客户端 | `ClientFactory` |
| `Client(name)`、`MustClient(name)` | 按名字取客户端 | `ClientFactory::getClient()` |
| `Ping(ctx)` | 启动时检查所有客户端连得上 | — |
| `Close()` | 关闭所有客户端 | — |

本包只管理客户端，不提供锁、队列、限流等功能；拿到客户端后直接用 go-redis 的 API。

## 特点

- **按名字管理**：缓存用 `default`、队列用 `queue`，每个名字单独配地址、库和连接池，业务代码只认名字。
- **单机、集群、哨兵一套配置**：由 `addrs` 和 `master_name` 决定用哪种客户端，取到的都是 `redis.UniversalClient`，换部署方式不用改代码。
- **配置错误一次报全**：`Validate` 检查所有客户端，每条错误都带配置路径，如 `redis.default.addrs: required`。
- **创建不连接**：`New` 只创建客户端，不连 Redis；启动时用 `Ping` 检查，所有连不上的客户端一次报出来。
- **和 cache 直接对接**：`Manager.Client` 的签名和 `mcache.Env.Redis` 一致，可以直接传给 `mcache.New`。

## 快速开始

`config.yaml`：

```yaml
redis:
  default:
    addrs: ["${REDIS_ADDR}"]
    password: "${REDIS_PASSWORD:-}"
  queue:
    addrs: ["10.0.0.5:6379"]
    db: 1
```

```go
func run(ctx context.Context) error {
	src, err := mconfig.Load("config.yaml")
	if err != nil {
		return err
	}
	var cfg mredis.Config
	if err := src.Decode("redis", &cfg); err != nil {
		return err
	}

	m, err := mredis.New(cfg) // 配置不对时返回所有错误
	if err != nil {
		return err
	}
	defer m.Close()

	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := m.Ping(pctx); err != nil { // 创建客户端不会连接 Redis，启动时用 Ping 检查
		return err
	}

	rdb := m.MustClient("default") // 启动装配阶段取一次，之后复用
	return rdb.Set(ctx, "greeting", "hello", time.Minute).Err()
}
```

`queue` 连不上时：

```text
mredis: ping queue: dial tcp 10.0.0.5:6379: connect: connection refused
```

用 [app](../app/README.md) 时不用自己创建：配了 `redis` 段，app 就创建 `Manager` 放在 `a.Redis`，启动时 Ping，`/readyz` 也会检查，关闭时在 cache 之后关闭。

## 配置

```yaml
redis:
  default:                       # 客户端名，由使用者决定
    addrs: ["${REDIS_ADDR}"]     # 一个地址是单机；多个地址是集群；配了 master_name 是哨兵
    username: ""                 # ACL 用户名
    password: "${REDIS_PASSWORD:-}"
    db: 0                        # 集群模式下不起作用
    master_name: ""              # 哨兵模式的主节点名，此时 addrs 是哨兵地址
    pool_size: 0                 # 0 用 go-redis 默认值
    min_idle_conns: 0
    dial_timeout: 5s
    read_timeout: 5s
    write_timeout: 5s
```

`Config` 是 `map[string]ClientConfig`，key 是客户端名。密码等敏感值用 `${VAR}` 从环境变量或 `.env` 读取，见 [mconfig](../mconfig/README.md#环境变量)。

| key | 默认值 | 说明 |
| --- | --- | --- |
| `addrs` | — | `host:port` 地址列表，至少一个，不能有空字符串 |
| `username` | 空 | ACL 用户名，可选 |
| `password` | 空 | 密码，可选 |
| `db` | `0` | 连上后选择的库编号，集群模式下不起作用 |
| `master_name` | 空 | 哨兵模式的主节点名，配了就是哨兵模式 |
| `pool_size` | `GOMAXPROCS` 的 10 倍 | 每个节点的最大连接数 |
| `min_idle_conns` | `0` | 每个节点保持的最少空闲连接数 |
| `dial_timeout` | `5s` | 每次建立连接的超时时间 |
| `read_timeout` | `5s` | 读超时 |
| `write_timeout` | 和 `read_timeout` 相同 | 写超时 |

数值和时间写 0 或不写时用 go-redis 的默认值（上表），不能为负。go-redis 用 `-1` 表示不设超时，这里负数会报错，超时不能关闭。

### 单机、集群、哨兵

客户端用 `redis.NewUniversalClient` 创建，按下面的规则选择类型：

| 配置 | 模式 | 客户端类型 | `addrs` 是 |
| --- | --- | --- | --- |
| 配了 `master_name` | 哨兵 | `*redis.Client` | 哨兵的地址，可以有多个 |
| 没配 `master_name`，`addrs` 有多个地址 | 集群 | `*redis.ClusterClient` | 集群的种子节点 |
| 没配 `master_name`，`addrs` 只有一个地址 | 单机 | `*redis.Client` | Redis 的地址 |

```yaml
redis:
  default:                         # 单机
    addrs: ["127.0.0.1:6379"]
  cluster:                         # 集群：至少写两个种子节点
    addrs: ["10.0.0.1:6379", "10.0.0.2:6379", "10.0.0.3:6379"]
  sentinel:                        # 哨兵：addrs 是哨兵，主节点由哨兵告知
    addrs: ["10.0.1.1:26379", "10.0.1.2:26379"]
    master_name: mymaster
    db: 1
```

- 集群只写一个种子节点时会被当成单机，集群至少写两个地址。
- 集群模式下 `db` 不起作用，校验不会报错，Redis Cluster 只有 0 号库。
- 哨兵模式下 `username`、`password` 用于连接主节点，哨兵本身需要认证时目前不支持，见[限制](#限制)。

### 校验

`Config.Validate` 检查每个客户端至少一个地址、地址不是空字符串、数值和时间不为负。所有错误按客户端名排序，用 `errors.Join` 一次返回：

```yaml
redis:
  default:
    addrs: ["127.0.0.1:6379", ""]
    read_timeout: -1s
  queue:
    db: 1
```

```text
redis.default.addrs[1]: must not be empty
redis.default.read_timeout: must not be negative
redis.queue.addrs: required
```

`New` 先调用 `Validate`，不通过时返回这个错误，不创建任何客户端。用 [mconfig](../mconfig/README.md#校验) 包时可以和其他段一起校验：`mconfig.Validate(redisCfg, cacheCfg, ...)`。空的 `Config` 是合法的，`New` 返回一个没有客户端的 `Manager`。

## 取客户端

```go
rdb, err := m.Client("default")
if errors.Is(err, mredis.ErrClientNotFound) {
	// 配置里没有 default
}

rdb := m.MustClient("default") // 没有配置时 panic，只在启动装配阶段使用
```

- 同一个名字始终返回同一个客户端，不要每次请求都取：在启动时取一次，交给需要它的服务保存。
- 客户端是 `redis.UniversalClient` 接口，单机、集群、哨兵都能用；需要集群专有的方法（如 `ForEachMaster`）时断言成 `*redis.ClusterClient`。
- 客户端可以并发使用，`Manager` 也可以并发使用：`New` 之后客户端不再变化。
- 不要自己 `Close` 取到的客户端，统一由 `Manager.Close` 关闭。

没有配置的名字返回的错误：

```text
mredis: client not found: session
```

## Ping

```go
ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
defer cancel()
if err := m.Ping(ctx); err != nil {
	return err // 启动失败
}
```

- 按名字顺序逐个 ping 所有客户端，所有错误用 `errors.Join` 合并，每条带客户端名：`mredis: ping queue: ...`。连得上的客户端不出现在错误里。
- 记得给 ctx 设超时：连不上时 go-redis 每个地址最多尝试 5 次，每次最多 `dial_timeout`，加上重试间隔，默认配置下要等很久。
- 集群模式下 Ping 只发给一个节点，不保证每个节点都连得上。
- 适合在启动时或健康检查里调用；业务代码不需要先 Ping 再执行命令，命令本身会建立连接。

## 关闭

```go
defer m.Close()
```

- 按名字倒序关闭所有客户端，所有错误用 `errors.Join` 合并。
- 多次调用安全，之后的调用返回第一次的结果。
- 关闭后客户端的命令都返回 `redis.ErrClosed`。用到这些客户端的组件（如 mcache 的 redis 驱动）要先关闭，再关闭 `Manager`。

## 和 cache 一起用

mcache 包的 redis 驱动通过 `mcache.Env.Redis` 按名字取客户端，`Manager.Client` 可以直接传进去：

```yaml
redis:
  default:
    addrs: ["${REDIS_ADDR}"]
cache:
  prefix: shop
  bins:
    default: {driver: redis, connection: default, ttl: 1h}   # connection 是 mredis 的客户端名
```

```go
import _ "github.com/qq1060656096/drugox/mcache/redis" // 注册 mcache 的 redis 驱动

cm, err := mcache.New(cacheCfg, mcache.Env{Redis: m.Client})
if err != nil {
	return err
}
defer m.Close()  // 后关
defer cm.Close() // 先关：cache 不会关闭 mredis 的客户端
```

多个 bin 可以共用一个客户端。`connection` 写了配置里没有的名字时，`mcache.New` 返回的错误里包着 `ErrClientNotFound`：

```text
mcache: open bin default: mredis: client not found: session
```

驱动的细节见 [mcache](../mcache/README.md#redis)。

## go-redis 的日志

go-redis 自己的内部日志（如连接池拨号失败）默认用标准库 `log` 写到标准错误，不经过 mlog：

```text
redis: 2026/12/10 23:52:55 pool.go:914: redis: connection pool: failed to dial after 5 attempts: dial tcp 127.0.0.1:1: connect: connection refused
```

需要写进 mlog 时用 `redis.SetLogger` 换掉，它是全局的，在启动时设置一次：

```go
type redisLogger struct{ l *slog.Logger }

func (r redisLogger) Printf(ctx context.Context, format string, v ...any) {
	r.l.WarnContext(ctx, fmt.Sprintf(format, v...))
}

redis.SetLogger(redisLogger{logger.Channel("redis")})
```

## 限制

下面这些 go-redis 支持，但配置里还没有对应的项，需要时再加：

| 没有 | 现状 |
| --- | --- |
| TLS（`rediss://`） | 只能明文连接 |
| 哨兵本身的认证（`SentinelUsername`、`SentinelPassword`） | 哨兵需要密码时连不上 |
| 单个种子节点的集群（`IsClusterMode`） | 一个地址总是单机，集群至少写两个地址 |
| 用 URL 配置（`redis://user:pass@host/0`） | 用 `addrs`、`password`、`db` 等字段 |
| 重试次数、`pool_timeout`、读写分离（`ReadOnly`、`RouteByLatency`）等其他选项 | 用 go-redis 的默认值 |
| 关闭超时（`-1`） | 负数报错 |

## 和 Drupal 的对应关系

Drupal 的 redis 模块只有一个连接，mredis 按名字管理多个客户端：

| Drupal（redis 模块） | mredis |
| --- | --- |
| `$settings['redis.connection']` | `redis.<客户端名>` |
| `$settings['redis.connection']['host']`、`['port']` | `addrs: ["host:port"]` |
| `$settings['redis.connection']['password']` | `password` |
| `$settings['redis.connection']['base']` | `db` |
| `$settings['redis.connection']['interface']`（PhpRedis、Predis） | 不需要选，固定用 go-redis |
| `ClientFactory::getClient()` | `Manager.Client(name)` |
| redis 模块的缓存后端（`cache.backend.redis`） | mcache 包的 redis 驱动，用 `connection` 选客户端 |

下面这些不做：

| 不做 | 原因和替代办法 |
| --- | --- |
| redis 模块的锁、队列、flood 后端 | 本包只管理客户端；需要时拿客户端用 go-redis 自己实现 |
| 封装 Redis 命令 | 直接用 go-redis 的 API，不再包一层 |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrClientNotFound` | `Client` 取了没有配置的名字；`MustClient` 用它 panic |

用 `errors.Is` 判断：

```go
if _, err := m.Client(name); errors.Is(err, mredis.ErrClientNotFound) {
	// ...
}
```

其他错误：

| 来源 | 错误 |
| --- | --- |
| `Validate`、`New` | 配置错误，用 `errors.Join` 一次返回，如 `redis.default.addrs: required` |
| `Ping` | 连不上的客户端，`mredis: ping <名字>: ...`，可以用 `errors.Is`、`errors.As` 取到 go-redis 的原始错误 |
| `Close` | 关闭失败的客户端，`mredis: close <名字>: ...` |

运行时的命令错误（如 `redis.Nil`）由 go-redis 返回，本包不处理。本包返回的错误文本都以 `mredis:` 开头，配置错误以配置路径 `redis.<名字>.<key>` 开头。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Config` | `map[string]ClientConfig`，客户端名 → 客户端配置 |
| `ClientConfig` | 一个客户端的配置，字段见[配置](#配置) |
| `(Config).Validate() error` | 校验所有客户端，错误一次返回 |
| `New(cfg) (*Manager, error)` | 校验配置并创建客户端，不连接 Redis |
| `Manager` | 按名字管理客户端，可以并发使用 |
| `(*Manager).Client(name) (redis.UniversalClient, error)` | 按名字取客户端，签名和 `mcache.Env.Redis` 一致 |
| `(*Manager).MustClient(name) redis.UniversalClient` | 同 `Client`，出错时 panic |
| `(*Manager).Ping(ctx) error` | 逐个 ping 所有客户端 |
| `(*Manager).Close() error` | 按名字倒序关闭所有客户端，多次调用安全 |
| `ErrClientNotFound` | 没有配置这个客户端 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mredis
```

## 测试

```bash
go test ./mredis/...
```

单元测试不连 Redis：用一个没有服务的地址（`127.0.0.1:1`）检查客户端类型、`Client`、`Ping` 失败和 `Close`。`example_test.go` 里的 `ExampleConfig_Validate` 带 `// Output:`，会作为测试运行；`ExampleNew`、`ExampleManager_Client_cache` 需要 Redis，只编译、不运行。

集成测试需要一个 Redis：

```bash
DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 go test -tags integration ./mredis/...
```

没有设置 `DRUGOX_TEST_REDIS_ADDR` 时，集成测试会被跳过。测试写入的 key 带 `drugox_test_mredis_` 前缀，结束时删除。

业务代码测试时可以不用 mredis，直接给服务传一个 `redis.UniversalClient`；需要真实的 Redis 时，在测试里用 `mredis.New` 连测试库，`t.Cleanup` 里 `Close`。
