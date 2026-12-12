# mredis

[简体中文](README.md) | English

The `mredis` package manages multiple [go-redis](https://github.com/redis/go-redis) clients by name: each name in the configuration maps to one `redis.UniversalClient`, where one address means standalone, several addresses mean a cluster, and setting `master_name` means Sentinel. Caches, distributed locks, queues and anything else that needs Redis all get their client from here; the same name always returns the same client, sharing one connection pool.

```go
import "github.com/qq1060656096/drugox/mredis"
```

| Name | Purpose | Drupal (redis module) |
| --- | --- | --- |
| `New(cfg)` | Validates the config and creates a client for each name | `ClientFactory` |
| `Client(name)`, `MustClient(name)` | Get a client by name | `ClientFactory::getClient()` |
| `Ping(ctx)` | Checks at startup that all clients can connect | — |
| `Close()` | Closes all clients | — |

This package only manages clients and provides no locks, queues, rate limiting or the like; once you have a client, use go-redis's API directly.

## Features

- **Managed by name**: use `default` for the cache and `queue` for queues; each name has its own address, database and connection pool, and business code only knows the name.
- **Standalone, cluster and Sentinel in one configuration**: `addrs` and `master_name` decide which kind of client is used, and you always get a `redis.UniversalClient`, so changing the deployment style doesn't change code.
- **All configuration errors reported at once**: `Validate` checks every client, and each error carries its configuration path, such as `redis.default.addrs: required`.
- **Creating doesn't connect**: `New` only creates clients and doesn't connect to Redis; check at startup with `Ping`, which reports all clients that can't connect at once.
- **Plugs straight into cache**: the signature of `Manager.Client` matches `mcache.Env.Redis`, so it can be passed directly to `mcache.New`.

## Quick start

`config.yaml`:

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

	m, err := mredis.New(cfg) // returns all errors when the config is wrong
	if err != nil {
		return err
	}
	defer m.Close()

	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := m.Ping(pctx); err != nil { // creating clients doesn't connect to Redis; check with Ping at startup
		return err
	}

	rdb := m.MustClient("default") // get it once during startup wiring and reuse it
	return rdb.Set(ctx, "greeting", "hello", time.Minute).Err()
}
```

When `queue` can't connect:

```text
mredis: ping queue: dial tcp 10.0.0.5:6379: connect: connection refused
```

When using [app](../app/README.en.md) you don't need to create it yourself: if a `redis` section is configured, app creates the `Manager` and keeps it in `a.Redis`, pings it at startup, includes it in the `/readyz` check, and closes it on shutdown after cache.

## Configuration

```yaml
redis:
  default:                       # client name, decided by the user
    addrs: ["${REDIS_ADDR}"]     # one address is standalone; several are a cluster; with master_name it is Sentinel
    username: ""                 # ACL username
    password: "${REDIS_PASSWORD:-}"
    db: 0                        # has no effect in cluster mode
    master_name: ""              # primary name in Sentinel mode; addrs are then the Sentinel addresses
    pool_size: 0                 # 0 uses the go-redis default
    min_idle_conns: 0
    dial_timeout: 5s
    read_timeout: 5s
    write_timeout: 5s
```

`Config` is a `map[string]ClientConfig`, whose key is the client name. Sensitive values such as passwords are read from environment variables or `.env` with `${VAR}`; see [mconfig](../mconfig/README.en.md#environment-variables).

| Key | Default value | Description |
| --- | --- | --- |
| `addrs` | — | List of `host:port` addresses, at least one, with no empty strings |
| `username` | empty | ACL username, optional |
| `password` | empty | Password, optional |
| `db` | `0` | Database number selected after connecting; has no effect in cluster mode |
| `master_name` | empty | Primary name in Sentinel mode; setting it means Sentinel mode |
| `pool_size` | 10 times `GOMAXPROCS` | Maximum connections per node |
| `min_idle_conns` | `0` | Minimum idle connections kept per node |
| `dial_timeout` | `5s` | Timeout for each connection attempt |
| `read_timeout` | `5s` | Read timeout |
| `write_timeout` | same as `read_timeout` | Write timeout |

When numbers and durations are 0 or omitted, go-redis's default (the table above) is used, and they must not be negative. go-redis uses `-1` for "no timeout", but here a negative value is an error, and timeouts can't be turned off.

### Standalone, cluster and Sentinel

Clients are created with `redis.NewUniversalClient`, and the type is chosen by these rules:

| Configuration | Mode | Client type | `addrs` is |
| --- | --- | --- | --- |
| `master_name` set | Sentinel | `*redis.Client` | The Sentinel addresses, possibly several |
| No `master_name`, several addresses in `addrs` | Cluster | `*redis.ClusterClient` | The cluster's seed nodes |
| No `master_name`, one address in `addrs` | Standalone | `*redis.Client` | The Redis address |

```yaml
redis:
  default:                         # standalone
    addrs: ["127.0.0.1:6379"]
  cluster:                         # cluster: write at least two seed nodes
    addrs: ["10.0.0.1:6379", "10.0.0.2:6379", "10.0.0.3:6379"]
  sentinel:                        # Sentinel: addrs are the Sentinels, and the primary is reported by Sentinel
    addrs: ["10.0.1.1:26379", "10.0.1.2:26379"]
    master_name: mymaster
    db: 1
```

- A cluster with only one seed node is treated as standalone; write at least two addresses for a cluster.
- `db` has no effect in cluster mode, and validation doesn't report it, because Redis Cluster has only database 0.
- In Sentinel mode `username` and `password` are used to connect to the primary; authentication for the Sentinels themselves is not supported yet, see [Limitations](#limitations).

### Validation

`Config.Validate` checks that each client has at least one address, that addresses are not empty strings, and that numbers and durations are not negative. All errors are sorted by client name and returned at once with `errors.Join`:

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

`New` calls `Validate` first, and returns this error without creating any client if it fails. With the [mconfig](../mconfig/README.en.md#validation) package you can validate together with other sections: `mconfig.Validate(redisCfg, cacheCfg, ...)`. An empty `Config` is valid, and `New` returns a `Manager` with no clients.

## Getting a client

```go
rdb, err := m.Client("default")
if errors.Is(err, mredis.ErrClientNotFound) {
	// there is no default in the config
}

rdb := m.MustClient("default") // panics when not configured; use only during startup wiring
```

- The same name always returns the same client. Don't get it on every request: get it once at startup and hand it to the services that need it.
- The client is the `redis.UniversalClient` interface, which works for standalone, cluster and Sentinel; when you need cluster-specific methods (such as `ForEachMaster`), assert it to `*redis.ClusterClient`.
- Clients are safe for concurrent use, and so is `Manager`: clients don't change after `New`.
- Don't `Close` the clients you get yourself; `Manager.Close` closes them all.

The error returned for a name that isn't configured:

```text
mredis: client not found: session
```

## Ping

```go
ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
defer cancel()
if err := m.Ping(ctx); err != nil {
	return err // startup failed
}
```

- All clients are pinged one by one in name order, and all errors are merged with `errors.Join`, each with its client name: `mredis: ping queue: ...`. Clients that connect don't appear in the error.
- Remember to set a timeout on ctx: when a connection fails, go-redis tries each address up to 5 times, each up to `dial_timeout`, plus the retry intervals, which takes a long time with the default configuration.
- In cluster mode Ping is sent to only one node, and doesn't guarantee that every node is reachable.
- It is suited to calling at startup or in health checks; business code doesn't need to Ping before running commands, since the command itself establishes the connection.

## Closing

```go
defer m.Close()
```

- Closes all clients in reverse name order and merges all errors with `errors.Join`.
- Safe to call multiple times; later calls return the first call's result.
- After closing, commands on the clients return `redis.ErrClosed`. Components that use these clients (such as mcache's redis driver) must be closed first, then the `Manager`.

## Using with cache

The mcache package's redis driver gets clients by name through `mcache.Env.Redis`, and `Manager.Client` can be passed in directly:

```yaml
redis:
  default:
    addrs: ["${REDIS_ADDR}"]
cache:
  prefix: shop
  bins:
    default: {driver: redis, connection: default, ttl: 1h}   # connection is the mredis client name
```

```go
import _ "github.com/qq1060656096/drugox/mcache/redis" // registers mcache's redis driver

cm, err := mcache.New(cacheCfg, mcache.Env{Redis: m.Client})
if err != nil {
	return err
}
defer m.Close()  // closes last
defer cm.Close() // closes first: cache doesn't close mredis's clients
```

Several bins can share one client. When `connection` names a client that isn't in the config, the error returned by `mcache.New` wraps `ErrClientNotFound`:

```text
mcache: open bin default: mredis: client not found: session
```

For driver details see [mcache](../mcache/README.en.md#redis).

## go-redis logging

go-redis's own internal logs (such as connection pool dial failures) are written to standard error with the standard library's `log` by default, bypassing mlog:

```text
redis: 2026/12/10 23:52:55 pool.go:914: redis: connection pool: failed to dial after 5 attempts: dial tcp 127.0.0.1:1: connect: connection refused
```

To send them to mlog, replace it with `redis.SetLogger`, which is global and should be set once at startup:

```go
type redisLogger struct{ l *slog.Logger }

func (r redisLogger) Printf(ctx context.Context, format string, v ...any) {
	r.l.WarnContext(ctx, fmt.Sprintf(format, v...))
}

redis.SetLogger(redisLogger{logger.Channel("redis")})
```

## Limitations

go-redis supports the following, but the configuration has no matching option yet; they will be added when needed:

| Missing | Current state |
| --- | --- |
| TLS (`rediss://`) | Only plaintext connections |
| Authentication for the Sentinels themselves (`SentinelUsername`, `SentinelPassword`) | Can't connect when Sentinel needs a password |
| A cluster with a single seed node (`IsClusterMode`) | One address is always standalone; a cluster needs at least two addresses |
| Configuring with a URL (`redis://user:pass@host/0`) | Use fields such as `addrs`, `password` and `db` |
| Retry counts, `pool_timeout`, read/write splitting (`ReadOnly`, `RouteByLatency`) and other options | go-redis defaults are used |
| Turning off timeouts (`-1`) | Negative values are errors |

## Relationship to Drupal

Drupal's redis module has a single connection, while mredis manages multiple clients by name:

| Drupal (redis module) | mredis |
| --- | --- |
| `$settings['redis.connection']` | `redis.<client name>` |
| `$settings['redis.connection']['host']`, `['port']` | `addrs: ["host:port"]` |
| `$settings['redis.connection']['password']` | `password` |
| `$settings['redis.connection']['base']` | `db` |
| `$settings['redis.connection']['interface']` (PhpRedis, Predis) | No choice needed; go-redis is always used |
| `ClientFactory::getClient()` | `Manager.Client(name)` |
| The redis module's cache backend (`cache.backend.redis`) | The mcache package's redis driver, choosing the client with `connection` |

What is not done:

| Not done | Reason and alternative |
| --- | --- |
| The redis module's lock, queue and flood backends | This package only manages clients; when needed, take a client and implement them yourself with go-redis |
| Wrapping Redis commands | Use go-redis's API directly, with no extra layer |

## Error handling

| Error | Scenario |
| --- | --- |
| `ErrClientNotFound` | `Client` was asked for a name that isn't configured; `MustClient` panics with it |

Check with `errors.Is`:

```go
if _, err := m.Client(name); errors.Is(err, mredis.ErrClientNotFound) {
	// ...
}
```

Other errors:

| Source | Error |
| --- | --- |
| `Validate`, `New` | Configuration errors, returned together with `errors.Join`, such as `redis.default.addrs: required` |
| `Ping` | A client that can't connect, `mredis: ping <name>: ...`; use `errors.Is` and `errors.As` to get go-redis's original error |
| `Close` | A client that failed to close, `mredis: close <name>: ...` |

Runtime command errors (such as `redis.Nil`) are returned by go-redis and not handled by this package. Error text returned by this package all starts with `mredis:`, and configuration errors start with the configuration path `redis.<name>.<key>`.

## API overview

| Name | Description |
| --- | --- |
| `Config` | `map[string]ClientConfig`, client name → client configuration |
| `ClientConfig` | One client's configuration; see [Configuration](#configuration) for the fields |
| `(Config).Validate() error` | Validates all clients, returning the errors at once |
| `New(cfg) (*Manager, error)` | Validates the config and creates clients, without connecting to Redis |
| `Manager` | Manages clients by name; safe for concurrent use |
| `(*Manager).Client(name) (redis.UniversalClient, error)` | Gets a client by name; the signature matches `mcache.Env.Redis` |
| `(*Manager).MustClient(name) redis.UniversalClient` | Same as `Client`, but panics on error |
| `(*Manager).Ping(ctx) error` | Pings all clients one by one |
| `(*Manager).Close() error` | Closes all clients in reverse name order; safe to call multiple times |
| `ErrClientNotFound` | This client is not configured |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mredis
```

## Tests

```bash
go test ./mredis/...
```

Unit tests don't connect to Redis: they use an address with no service behind it (`127.0.0.1:1`) to check client types, `Client`, `Ping` failures and `Close`. `ExampleConfig_Validate` in `example_test.go` has `// Output:` and runs as a test; `ExampleNew` and `ExampleManager_Client_cache` need Redis, so they are only compiled, not run.

Integration tests need a Redis:

```bash
DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 go test -tags integration ./mredis/...
```

When `DRUGOX_TEST_REDIS_ADDR` is not set, the integration tests are skipped. Keys written by tests carry the `drugox_test_mredis_` prefix and are deleted when the tests finish.

Tests of business code can do without mredis and just pass a `redis.UniversalClient` to the service; when a real Redis is needed, connect to a test database with `mredis.New` in the test and `Close` in `t.Cleanup`.
