# mcache

[简体中文](README.md) | English

The `mcache` package manages caches the way Drupal's cache bins do: each bin is configured separately with its own driver, default expiry and isolation scope, keys get a prefix automatically, and a bin can be isolated per tenant.

```go
import "github.com/qq1060656096/drugox/mcache"
```

Drivers are registered the way `database/sql` does it: this package imports no drivers, and the application blank-imports the driver packages it needs. Three drivers are built in:

| Driver | Package | Purpose |
| --- | --- | --- |
| `memory` | `mcache/memory` | In-process cache with LRU eviction; suited to single-machine deployments, in-process hot data and tests |
| `redis` | `mcache/redis` | Redis cache, shared across instances |
| `null` | `mcache/null` | Stores nothing; reads never hit. Use it to turn off a bin |

## Features

- **Configured per bin**: each bin picks its own driver, default expiry and isolation scope; switching drivers only changes configuration, not code.
- **Automatic key prefix**: `<prefix>:<bin>:<key>`, so multiple bins and multiple applications can share one Redis without conflicts.
- **Per-tenant isolation**: a bin with `scope: tenant` takes the tenant ID from ctx and puts it into the key; when ctx has no tenant ID it returns `ErrNoTenant` right away instead of quietly reading or writing a global key.
- **Cache stampede protection**: `Remember` merges concurrent computations of the same key within the process, so when a hot key expires only one request queries the database.
- **One round trip for batches**: `GetMulti` and `SetMulti` need only one round trip for a batch of keys; the redis driver uses a pipeline and does not raise `CROSSSLOT` in cluster mode.
- **All configuration errors reported at once**: configuration errors from all bins are returned together with `errors.Join`, each with its configuration path.

## Quick start

`config.yaml`:

```yaml
cache:
  prefix: myshop                 # global prefix, usually the application name
  bins:
    default:
      driver: redis
      connection: default        # redis driver option: which Redis client to use
      ttl: 1h                    # default expiry; 0 or omitted means no expiry
    tenant_data:
      driver: redis
      connection: default
      scope: tenant              # isolate per tenant
      ttl: 10m
    local:
      driver: memory
      max_entries: 10000         # memory driver option: maximum number of entries
      ttl: 1m
```

Code:

```go
import (
	"github.com/redis/go-redis/v9"

	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory" // a blank import registers the driver
	_ "github.com/qq1060656096/drugox/mcache/null"
	_ "github.com/qq1060656096/drugox/mcache/redis"
	"github.com/qq1060656096/drugox/mconfig"
)

func newCache(src *mconfig.Source, rdb redis.UniversalClient) (*mcache.Manager, error) {
	var cfg mcache.Config
	if err := src.Decode("cache", &cfg); err != nil {
		return nil, err
	}
	// the redis driver looks up the client by the connection name in the config; the application creates and closes the client
	env := mcache.Env{
		Redis: func(name string) (redis.UniversalClient, error) {
			if name != "default" {
				return nil, fmt.Errorf("redis connection %q is not configured", name)
			}
			return rdb, nil
		},
	}
	return mcache.New(cfg, env) // New validates the config first
}
```

Usage:

```go
m, err := newCache(src, rdb)
if err != nil {
	return err
}
defer m.Close()

c := m.MustBin("default") // get it once during startup wiring and reuse it; the same name always returns the same instance

// read the cache first, and compute and write it if missing; ttl 0 uses the bin's default (1h here)
u, err := mcache.Remember(ctx, c, "user:1", 0, func(ctx context.Context) (User, error) {
	return loadUser(ctx, 1)
})

// delete the cache after the data changes; the next read recomputes it
err = c.Delete(ctx, "user:1")
```

`Manager` and the `Cache` it returns are both safe for concurrent use.

## Configuration

```go
type Config struct {
	Prefix string               `mapstructure:"prefix"`
	Bins   map[string]BinConfig `mapstructure:"bins"`
}

type BinConfig struct {
	Driver  string         `mapstructure:"driver"`
	Scope   string         `mapstructure:"scope"`
	TTL     time.Duration  `mapstructure:"ttl"`
	Options map[string]any `mapstructure:",remain"` // the remaining keys, passed to the driver
}
```

| Field | Description |
| --- | --- |
| `prefix` | Global key prefix, usually the application name; when empty, keys have no such segment. When several applications share one Redis, give each a different prefix |
| `bins.<name>` | A bin name may only contain lowercase letters, digits and underscores |
| `bins.<name>.driver` | Required; the driver name, which must already be registered (that is, the driver package is blank-imported) |
| `bins.<name>.scope` | `global` (default) or `tenant`; see [Per-tenant isolation](#per-tenant-isolation) |
| `bins.<name>.ttl` | Default expiry, such as `30s` or `1h`; 0 or omitted means no expiry; must not be negative |
| `bins.<name>.<other>` | Keys other than `driver`, `scope` and `ttl` are the driver's own options; see [Drivers](#drivers). Options the driver doesn't recognize make `New` return an error |

`Config.Validate` validates bin names, `driver`, `scope` and `ttl`, and returns all errors at once, each with its configuration path:

```text
cache.bins.Local: invalid bin name, only a-z, 0-9 and _ are allowed
cache.bins.default.driver: required
cache.bins.local.scope: invalid scope "user", must be global or tenant
cache.bins.orders.driver: mcache: unknown driver "memcache"
```

`New` calls `Validate` first. `Config` implements `mconfig.Validator`, so it can also be validated together with other components' configuration using `mconfig.Validate`, reporting the errors of all components at once. Driver options are validated by the driver when `New` creates the Store, and the error carries the bin name, such as `mcache: open bin default: connection is required`. If creating a bin fails, `New` closes the Stores already created before returning.

## Key format

```text
global: <prefix>:<bin>:<key>
tenant: <prefix>:<bin>:t:<tenant ID>:<key>
```

For example, with `prefix: myshop`, `user:1` in the `default` bin is stored as `myshop:default:user:1`, and `settings` in the `tenant_data` bin under tenant `acme` is stored as `myshop:tenant_data:t:acme:settings`.

Callers pass only their own key (such as `user:1`); the bin adds the prefix and tenant ID automatically. The keys in a `GetMulti` result are also the keys that were passed in, without the prefix.

## Reading and writing

### Expiry

Everywhere a ttl is accepted (`Set`, `SetMultiTTL`, `Item.TTL`, `SetJSON`, `Remember` and so on) it means the same thing:

| ttl | Meaning |
| --- | --- |
| `0` | Use the bin's default expiry (no expiry if the bin's `ttl` is also 0) |
| Greater than 0 | Expire after the given duration |
| Less than 0 | Never expire |

### Single key

```go
if err := c.Set(ctx, "user:1", data, 10*time.Minute); err != nil {
	return err
}

b, err := c.Get(ctx, "user:1")
switch {
case errors.Is(err, mcache.ErrMiss):
	// does not exist or has expired
case err != nil:
	// Redis unreachable, no tenant ID in ctx, and so on
}

err = c.Delete(ctx, "user:1", "user:2") // can delete several at once; keys that don't exist are ignored
```

### Batches

To read several keys at once on a list page, use `GetMulti`, then write the misses back with `SetMulti` or `SetMultiTTL` after computing them:

```go
keys := []string{"user:1", "user:2", "user:3"}
got, err := c.GetMulti(ctx, keys...) // one round trip; keys that missed are not in got
if err != nil {
	return err
}

// the same expiry for the whole batch
err = c.SetMultiTTL(ctx, map[string][]byte{"user:2": b2, "user:3": b3}, time.Hour)

// a separate expiry for each item
err = c.SetMulti(ctx, map[string]mcache.Item{
	"user:2": {Value: b2, TTL: time.Hour},
	"user:3": {Value: b3, TTL: 0}, // 0 uses the bin's default
})
```

- When every key misses, `GetMulti` returns an empty map rather than `ErrMiss`; when `err` is nil the result is non-nil and can be added to directly.
- `SetMulti` and `SetMultiTTL` are not atomic: on error, part of the batch may already have been written.
- Drivers don't split batches; the caller controls how many keys a batch holds, ideally within a few hundred.

### Clear a bin

```go
err := c.DeleteAll(ctx)
```

Deletes all keys of this bin; for a tenant-isolated bin it deletes only the current tenant's keys. To invalidate a group of keys together, put them in a separate bin and use `DeleteAll`.

The redis driver's `DeleteAll` walks the whole Redis node with `SCAN`, and its duration depends on the total number of keys in Redis. Don't call it frequently on the request path; see [redis](#redis).

### JSON

To store and load structs, use the JSON helper functions, named after the matching `Cache` method plus `JSON`:

| Function | Matching method | Description |
| --- | --- | --- |
| `GetJSON[T](ctx, c, key)` | `Get` | Returns `ErrMiss` when the key doesn't exist, and an error when decoding fails |
| `SetJSON(ctx, c, key, v, ttl)` | `Set` | |
| `GetMultiJSON[T](ctx, c, keys...)` | `GetMulti` | Values that can't be decoded (for example because the structure of `T` changed) are treated as misses and left out of the result |
| `SetMultiJSON[T](ctx, c, items)` | `SetMulti` | `items` is a `map[string]JSONItem[T]`, with a separate expiry for each item |
| `SetMultiTTLJSON[T](ctx, c, items, ttl)` | `SetMultiTTL` | The same expiry for the whole batch |

In a batch write, if any item fails to encode, nothing is written.

```go
keys := []string{"user:1", "user:2", "user:3"}
got, err := mcache.GetMultiJSON[User](ctx, c, keys...) // keys that missed are not in got
if err != nil {
	return err
}
missed := loadMissing(ctx, keys, got)                  // query the database for the misses, returning map[string]User
err = mcache.SetMultiTTLJSON(ctx, c, missed, time.Hour) // write back to the cache with the same expiry for the whole batch
```

## Remember

`Remember` reads the cache first, and if the value is missing it calls `fn` and writes the result to the cache. Values are JSON-encoded:

```go
u, err := mcache.Remember(ctx, c, "user:1", time.Hour, func(ctx context.Context) (User, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second) // the ctx fn receives is not canceled with the caller; set your own timeout
	defer cancel()
	return loadUser(ctx, 1)
})
```

| Case | Result |
| --- | --- |
| Hit | Returns the cached value directly without calling `fn` |
| Missing (`ErrMiss`), or the cached value can't be decoded | Calls `fn`, writes the result to the cache and returns it |
| `fn` returns an error | Returns the error and doesn't write the cache |
| Reading the cache fails (other than `ErrMiss`, such as `ErrNoTenant` or Redis unreachable) | Returns the error without calling `fn` |
| The result of `fn` can't be encoded (such as `NaN`) | Returns the zero value and an error |
| Writing the cache fails | Returns the result of `fn` and the write error |
| `fn` panics | Converted to an error and returned to all waiting callers; the process doesn't crash |

The returned value is always decoded from JSON, the same on hit and miss: fields tagged `json:"-"` and unexported fields are zero values.

### Stampede protection

For concurrent calls with the same full key (including the tenant ID) in the same bin, when the key misses only one `fn` runs and writes the cache at a time. The other calls wait for its result and each decodes it themselves, so they don't share the same value.

- Merging happens only within the process: each of several instances runs `fn` at most once.
- The ctx that `fn` receives is `context.WithoutCancel(ctx)`: values such as the tenant ID are still there, but it is not canceled with the caller, so other callers don't all fail when the first caller disconnects. So `fn` must set its own timeouts for database queries and the like.
- When the caller's own ctx ends, `Remember` returns `ctx.Err()` immediately, while `fn` keeps running and writes the cache.
- When `c` is not a bin returned by `Manager.Bin` (for example a `Cache` you implement yourself in tests), nothing is merged and `fn` runs directly with the caller's ctx.

## Per-tenant isolation

A bin with `scope: tenant` takes the tenant ID from ctx with `mtenant.IDFromContext` and puts it into the key, so data of different tenants is invisible to each other. The tenant ID is usually put into ctx on the request path by `mtenant.Middleware`.

```go
c := m.MustBin("tenant_data")

acme := mtenant.WithID(ctx, "acme") // on the request path the tenant middleware puts it into ctx; here we do it by hand
_ = c.Set(acme, "settings", []byte("acme settings"), 0)

globex := mtenant.WithID(ctx, "globex")
_, err := c.Get(globex, "settings") // same key, but other tenants can't see it
errors.Is(err, mcache.ErrMiss)       // true

_, err = c.Get(context.Background(), "settings") // no tenant ID in ctx
errors.Is(err, mcache.ErrNoTenant)                // true
```

- When ctx has no tenant ID, every `Cache` method (including `Remember`) returns `ErrNoTenant` directly and never reads or writes a global key.
- The tenant ID must pass `mtenant.ValidID` (1 to 64 characters, only `A-Z`, `a-z`, `0-9`, `_` and `-`), otherwise an error is returned, so that tenant `a`'s `DeleteAll` can't delete tenant `a:b`'s keys.
- `DeleteAll` deletes only the current tenant's keys.
- A bin with `global` scope ignores the tenant ID in ctx and is shared by all tenants.

## Drivers

| Driver | Options | Description |
| --- | --- | --- |
| `memory` | `max_entries` | Maximum number of entries; the least recently used are evicted beyond it; 0 or omitted means unlimited |
| `redis` | `connection` | Required; which Redis client to use, looked up by name through `Env.Redis` |
| `null` | none | Any option is an error |

### memory

```go
import _ "github.com/qq1060656096/drugox/mcache/memory"
```

- Data lives only in the current process and is not shared between instances. In multi-instance deployments, `Delete` and `DeleteAll` also delete only the data in the current process; the old value of the same key in other instances stays until it expires or is evicted. If all instances must see changes immediately, use the redis driver.
- Expired entries are not cleaned up in the background: they are deleted when a read finds them expired, or evicted by the LRU. Without `max_entries`, entries that are written and never read again occupy memory forever, so **set `max_entries` in production**.
- Values are copied on write and on read, so a caller modifying its own slice afterward doesn't affect the cached data.
- `DeleteAll` has to walk all entries.

You can also use it directly without a `Manager`: `memory.New(maxEntries)` returns a `*memory.Store` that implements `mcache.Store`, and `Len()` returns the current number of entries (including those that have expired but haven't been deleted yet).

### redis

```go
import _ "github.com/qq1060656096/drugox/mcache/redis"
```

- The client is created and managed by the application and passed in by name through `mcache.Env.Redis`; several bins can share one client, and `Manager.Close` does not close the client.
- `New` returns an error when `Env.Redis` isn't provided, `connection` isn't set, or `Env.Redis` returns an error.
- `GetMulti`, `SetMulti` and `Delete` use a pipeline to send `GET`, `SET` and `UNLINK` key by key: a batch needs only one round trip, and cluster mode doesn't raise `CROSSSLOT` because keys are spread across different slots.
- `DeleteAll` deletes in batches with `SCAN` + `UNLINK`, never uses `KEYS`, and doesn't block Redis for long; in cluster mode it runs on each primary node separately. `SCAN` has to walk all keys on a node, so its duration depends on the total number of keys in Redis, not on the number of keys in this bin.

### null

```go
import _ "github.com/qq1060656096/drugox/mcache/null"
```

To turn off a bin during development or troubleshooting, change only the configuration, not the code:

```yaml
cache:
  bins:
    default:
      driver: null   # also delete the old driver options (such as connection); the null driver accepts no options
```

On such a bin `Remember` calls `fn` every time. After a tenant-isolated bin is switched to the null driver, ctx must still contain a tenant ID, because that check lives in the bin and is independent of the driver.

## Writing a driver

A driver implements `Store`, provides a `Factory`, and registers it with `Register` in the driver package's `init()`:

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

The `Store` contract:

- It handles only full keys and doesn't care about prefixes or tenants; it must be safe for concurrent use.
- A `ttl` passed to `Set`, or a `TTL` on an item passed to `SetMulti`, that is less than or equal to 0 means no expiry (the bin has already converted 0 to the default).
- `Get` returns `ErrMiss` when the key doesn't exist or has expired; `GetMulti` returns only the keys that hit, doesn't return `ErrMiss` even when all of them miss, and doesn't return partial results on error.
- `DeletePrefix` deletes all keys starting with `prefix` (`DeleteAll` uses it).
- Batch methods should use one round trip whenever possible.
- `Close` releases only resources the driver created itself, and doesn't close shared clients obtained from `Env`.

Example:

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

- `DecodeOptions` decodes the bin's driver options into a struct: unknown options are an error; strings are converted to the target type automatically (after `${VAR}` is expanded in the config, everything is a string); `time.Duration` fields accept forms like `"30s"`; fields absent from the options keep their values, so you can fill in default values before decoding.
- When you need a Redis client, get it by name from `env.Redis`; don't create a connection yourself.
- Errors returned by a `Factory` don't need to include the package name or bin name; `New` adds them uniformly, such as `mcache: open bin default: addr is required`.
- `Register` panics on a duplicate name or a nil `Factory`, like `database/sql.Register`. `Drivers()` returns the registered driver names.

## Relationship to Drupal

| Drupal | drugox |
| --- | --- |
| cache bin (`cache.default`, `cache.render`) | `cache.bins.<name>`, `Manager.Bin(name)` |
| `CacheBackendInterface` | `Cache` |
| `get()` | `Cache.Get`, returns `ErrMiss` when missing |
| `getMultiple()` | `Cache.GetMulti`; keys that missed are not in the result |
| `set()` | `Cache.Set`; ttl 0 uses the bin's default |
| `setMultiple()` | `Cache.SetMulti` (separate expiry per item), `Cache.SetMultiTTL` (one for the whole batch) |
| `delete()`, `deleteMultiple()` | `Cache.Delete(ctx, keys...)` |
| `deleteAll()` | `Cache.DeleteAll` |
| `NullBackend` | the null driver |
| Assigning a backend to a bin in `settings.php` | Writing `driver` for the bin in the config |

What is not done:

| Not done | Reason and alternative |
| --- | --- |
| cache tags | They need an extra invalidation counter stored per tag and one more lookup on every read, and mainly serve Drupal's entity and render caches. To invalidate a group of keys together, put them in a separate bin and use `DeleteAll`, or set a shorter ttl |
| `invalidate()` and the `$allow_invalid` of `get()` | They need a layer of metadata on every value, which changes the storage format; they are mainly used to prevent stampedes, and `Remember` already merges concurrent requests |
| Multi-level caches (`ChainedFastBackend`, `BackendChain`) | A memory bin is inconsistent across instances; see [memory](#memory) |
| `garbageCollection()`, `removeBin()` | Redis has native expiry; the memory driver deletes expired entries on read and also has LRU eviction |
| cache contexts, `VariationCache` | They serve the render cache; use `scope: tenant` for per-tenant isolation |

## Error handling

| Error | Scenario |
| --- | --- |
| `ErrMiss` | The key doesn't exist or has expired (`Get`, `GetJSON`) |
| `ErrNoTenant` | A tenant-isolated bin, and ctx has no tenant ID |
| `ErrBinNotFound` | The bin requested from `Manager.Bin` is not configured |
| `ErrUnknownDriver` | The bin's driver is not registered, usually because the driver package was not blank-imported |

They may all come back wrapped; check them with `errors.Is`:

```go
c, err := m.Bin("orders")
if errors.Is(err, mcache.ErrBinNotFound) {
	// the config has no bin named orders
}
```

Other errors returned by this package start with `mcache:`, such as `mcache: invalid tenant id "a:b"` for an invalid tenant ID, and `mcache: decode "user:1": ...` for a JSON decoding failure. Driver network errors (such as Redis being unreachable) are returned as is.

## API overview

| Name | Description |
| --- | --- |
| `New(cfg, env) (*Manager, error)` | Validates the config and creates a Store for each bin with its own driver, in bin-name order |
| `(Config).Validate() error` | Validates the config, returning all errors at once |
| `(*Manager).Bin(name) (Cache, error)` | Returns a bin; the same name always returns the same instance; returns `ErrBinNotFound` when not configured |
| `(*Manager).MustBin(name) Cache` | Same as `Bin`, but panics on error; use it only during startup wiring |
| `(*Manager).Close() error` | Closes all Stores in the reverse order of creation; safe to call multiple times |
| `Cache` | `Get`, `GetMulti`, `Set`, `SetMulti`, `SetMultiTTL`, `Delete`, `DeleteAll` |
| `Item` | One item of a batch write: `Value`, `TTL` |
| `GetJSON`, `SetJSON`, `GetMultiJSON`, `SetMultiJSON`, `SetMultiTTLJSON` | JSON helper functions; see [JSON](#json) |
| `JSONItem[T]` | One item written by `SetMultiJSON`: `Value`, `TTL` |
| `Remember(ctx, c, key, ttl, fn) (T, error)` | Reads the cache first, and if missing calls `fn` and writes the result, merging concurrent calls |
| `ScopeGlobal`, `ScopeTenant` | A bin's isolation scope, that is `global` and `tenant` in the config |
| `Register(name, f)` | Registers a driver; call it in the driver package's `init()` |
| `Drivers() []string` | The registered driver names, sorted |
| `DecodeOptions(options, out) error` | Decodes a bin's driver options into a struct, for use in a driver's `Factory` |
| `Store`, `Factory`, `Env` | For writing drivers; see [Writing a driver](#writing-a-driver) |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mcache
```

## Tests

```bash
go test ./cache/...
```

The examples in `example_test.go` (`ExampleRemember`, `ExampleGetMultiJSON`, `ExampleCache_tenantScope`) run as tests, so the output stays consistent with the documentation.

Unit tests of business code can simply configure a bin with the memory driver, with no Redis needed:

```go
m, err := mcache.New(mcache.Config{
	Bins: map[string]mcache.BinConfig{"default": {Driver: "memory"}},
}, mcache.Env{})
```

Integration tests of the redis driver need a real Redis, and are skipped when `DRUGOX_TEST_REDIS_ADDR` is not set:

```bash
DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 go test -tags integration ./cache/...
```

Keys in integration tests all carry the random prefix `drugox_test_cache_` and are deleted when the tests finish.
