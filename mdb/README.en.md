# mdb

[简体中文](README.md) | English

`mdb` manages connection pools by **group name and connection name**. Create a `Manager` at startup. Call `conn.DB()` to get a native `*gorm.DB` and use GORM for queries, writes, and transactions.

## Features

| Task | How to do it |
| --- | --- |
| [Share the default database and transactions across modules](#default-database-and-context) | Call `mdb.Default.DB(ctx)` in repositories and `mdb.Default.Transaction(ctx, fn)` to start a transaction |
| [Read and write to one database](#single-database) | Look up the connection with `m.Conn("business", "master")` and reuse `conn.DB()` |
| [Commit several writes together](#transactions) | Use the same `tx` for every write in a `db.Transaction` callback |
| [Place orders concurrently](#concurrent-transactions) | Share `db` and call `Transaction` separately for each request |
| [Give a new database its own pool](#adding-connections-at-runtime) | Call `AddConn` with a complete configuration or derive one with `WithDatabase` |
| [Share a pool across tenant databases](#multi-tenancy) | Call `Use` inside a GORM `Connection` callback before running queries or starting a transaction |

**You don't need to release an `mdb.Connection` at the end of a request.** The `database/sql` package manages physical connections. Call `m.Close()` at shutdown to close all pools.

## Quick start

Save this example as `main.go` in a Go module that already depends on drugox. Run `go run main.go` with cgo enabled. The program inserts a product into an in-memory SQLite database, reads its stock level, and prints `3`. No database server is required.

```go
package main

import (
    "context"
    "fmt"

    "github.com/qq1060656096/drugox/mdb"
    _ "github.com/qq1060656096/drugox/mdb/sqlite"
)

// Product 记录商品库存。
type Product struct {
    ID    uint
    Stock int
}

// Order 记录一次购买，每次购买一件商品。
type Order struct {
    ID        uint
    ProductID uint
}

func main() {
    m, err := mdb.New(context.Background(), mdb.Config{
        "business": {
            "master": {Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1},
        },
    })
    if err != nil {
        panic(err)
    }
    defer m.Close()

    db := m.MustConn("business", "master").DB()
    if err := db.AutoMigrate(&Product{}, &Order{}); err != nil {
        panic(err)
    }
    p := Product{Stock: 3}
    if err := db.Create(&p).Error; err != nil {
        panic(err)
    }

    var saved Product
    if err := db.Where("id = ?", p.ID).First(&saved).Error; err != nil {
        panic(err)
    }
    fmt.Println(saved.Stock) // 3
}
```

You choose both names. Here, `business` is the group and `master` is a connection in that group. Use `MustConn` at startup for a required connection. It panics if the lookup fails. At runtime, use [`Conn`](#single-database) so you can handle the error.

## Configuration

`mdb.Config` is a nested map. Each `cfg[group][name]` holds an `mdb.ConnConfig`. In this MySQL example, `master` connects directly to `shop_01`, while several databases share the `cluster_1` pool.

```yaml
database:
  business:
    master:
      driver: mysql
      dsn: "${SHOP_DSN}"
      max_open_conns: 10
    cluster_1:
      driver: mysql
      dsn: "${CLUSTER_DSN}"
      max_open_conns: 30
      max_idle_conns: 5
      conn_max_lifetime: 3600
      conn_max_idle_time: 300
      open_timeout: 5
```

Your application expands environment variables, decodes the `database` section into an `mdb.Config`, and registers the [drivers](#drivers) it needs through blank imports. The example requires `import _ "github.com/qq1060656096/drugox/mdb/mysql"`. Keep connection strings (DSNs) out of logs because they can contain passwords.

| Key | Go field | Meaning | If omitted or zero |
| --- | --- | --- | --- |
| `driver` | `Driver` | Registered driver name | Required |
| `dsn` | `DSN` | Connection string for the driver | Required |
| `max_open_conns` | `MaxOpenConns` | Maximum open physical connections in the pool | Unlimited |
| `max_idle_conns` | `MaxIdleConns` | Maximum idle connections to keep | Default from `database/sql` |
| `conn_max_lifetime` | `ConnMaxLifetime` | Maximum connection lifetime in seconds | Unlimited |
| `conn_max_idle_time` | `ConnMaxIdleTime` | Maximum idle time per connection in seconds | Unlimited |
| `open_timeout` | `OpenTimeout` | How long to wait for the database when opening a pool, in seconds | 10 seconds |

Group and connection names must be nonempty. All numeric settings must be nonnegative. In URL DSNs, percent-encode special characters in the user name and password (`@` as `%40`, `/` as `%2F`, `?` as `%3F`, `#` as `%23`, `%` as `%25`); validation fails if the URL cannot be parsed. MySQL DSNs are not URLs, so write the password as is. `cfg.Validate()` checks the configuration and driver registrations without contacting a database. `mdb.New(ctx, cfg)` validates the entire configuration, then opens pools in order by group and connection name. If any pool fails to open, the manager closes the pools it already opened.

If a database accepts connections but never responds, opening a pool waits at most `open_timeout`. The error names the group and connection, as in `mdb: open business.cluster_1: no response within 5s (open_timeout): context deadline exceeded`. Cancel `ctx` to stop waiting earlier. Once a pool is open, each statement is limited by the `ctx` of its own call.

### Logging and GORM configuration

Options passed to `New` apply to every pool the manager opens, including pools opened later with `AddConn`, `AcquireConn` or `ResolveConn`.

```go
func openManager(ctx context.Context, cfg mdb.Config) (*mdb.Manager, error) {
    return mdb.New(ctx, cfg,
        mdb.WithLogger(slog.Default().With("component", "mdb")),
        mdb.WithGormConfig(func(c *gorm.Config) {
            c.TranslateError = true
        }),
    )
}
```

- `WithLogger` sets the logger for SQL statements. The last call wins. Omitting the option or passing `nil` in the last call selects `slog.Default()`.
- Failed statements are logged at ERROR and those slower than 200 milliseconds at WARN. Record-not-found does not count as a failure. Everything else is logged at DEBUG and appears only when the logger has DEBUG enabled. In an application, set `log.level` to `debug` in the configuration; see [mlog: levels](../mlog/README.md#级别). To see a single statement, call `db.Debug()`, which logs it at INFO.
- The SQL in the log includes parameter values, which helps with troubleshooting. For a statement that writes sensitive data such as ID or phone numbers, turn logging off with `logger.Discard` (`gorm.io/gorm/logger`). Other statements are still logged:

  ```go
  // The parameters include an ID number, so keep this statement out of the SQL log
  err = db.Session(&gorm.Session{Logger: logger.Discard}).Create(&rec).Error
  if mdb.IsDuplicatedKey(db, err) {
      return biz.ErrIDNumberTaken
  }
  return err
  ```

  This only turns off the SQL log. The error itself can contain values too. On MySQL and SQL Server, a unique key conflict spells out the duplicate value, for example `Duplicate entry '110101199001011234' for key ...`. If you return it as is, it ends up in the logs of the layers above, such as `error.msg` of `http request failed`. Replace it with a business error as shown, without wrapping the original error with `%w`. See [Duplicate keys](#duplicate-keys).
- Each entry includes `group` and `connection`. The switch statement and subsequent queries in that session also include `database`.
- Each pool gets a fresh `gorm.Config`. The manager runs `WithGormConfig` callbacks in order, skipping `nil` callbacks. Switching databases preserves a custom `Logger`. Avoid calling `AddConn`, `AcquireConn`, `ResolveConn` or `Close` on the same manager from a callback.
- Times that GORM writes on its own (`CreatedAt`, `UpdatedAt`, `gorm.DeletedAt`) are in UTC, whatever the time zone of the process. Set `NowFunc` in a callback to use a different clock.

## Default database and context

`m.Default()` looks up `m.Conn("default", "default")`. Both it and `m.MustDefault()` return a `*mdb.Connection`. The latter panics on lookup failure. Use `conn.DB()` for the GORM root handle.

`mdb.Default` is a role of type `mdb.Database`. The application binds the default database for module startup, HTTP requests, commands, jobs and consumers. When using the package on its own, bind a handle before calling application code.

```go
// Bind manually only when using mdb on its own. app binds the default at entry.
ctx = mdb.Default.WithDB(ctx, m.MustDefault().DB())
```

The service starts a transaction when several changes must commit together. The use case passes the callback context to each repository. Each repository obtains its handle in exactly the same way for ordinary calls and transactions.

```go
// service
func (s *OrderService) PlaceOrder(ctx context.Context, id uint64) error {
    return mdb.Default.Transaction(ctx, func(txCtx context.Context) error {
        return s.uc.PlaceOrder(txCtx, id)
    })
}

// data
func (r *orderRepo) Save(ctx context.Context, order *Order) error {
    db, err := mdb.Default.DB(ctx)
    if err != nil {
        return err
    }
    return db.Create(order).Error
}
```

For ordinary calls, pass the original `ctx`. `DB(ctx)` attaches the current context to the bound GORM session. It preserves the pool or transaction without promising pointer identity.

Define another role with `const audit mdb.Database = "audit"`. A transaction only replaces its own role in the child context. A missing binding returns `ErrDatabaseNotFound`. For the places to bind a role in an `app` project, see [app: use a second database](../app/README.md#用第二个数据库) (in Chinese). With a native GORM transaction, bind `txCtx := mdb.Default.WithDB(ctx, tx)` inside the callback. Never use the child context after the transaction or pinned connection callback returns.

## Single database

Repeated calls to `m.Conn("business", "master")` on the same manager return the same `*mdb.Connection` until the pool is replaced. Its `DB()` method returns the shared GORM root handle. Neither lookup checks out a physical connection.

```go
func loadProduct(ctx context.Context, m *mdb.Manager, id uint) (Product, error) {
    conn, err := m.Conn("business", "master")
    if err != nil {
        return Product{}, err
    }
    var p Product
    err = conn.DB().WithContext(ctx).Where("id = ?", id).First(&p).Error
    return p, err
}
```

You can pass `conn.DB()` to several repositories. For each request, start from the root handle with `db.WithContext(ctx)`. Keep query conditions and result variables local to the operation. Reusing a query after calling `Where` can carry its conditions into another request.

### Create, read, update, and delete

Each row shows a separate operation. Here, `db` is the result of `conn.DB().WithContext(ctx)`, `p` is a `Product`, and `id` is the product's primary key.

| Operation | GORM call |
| --- | --- |
| Insert | `db.Create(&Product{Stock: 3}).Error` |
| Find by primary key | `db.Where("id = ?", id).First(&p).Error` |
| Update stock | `db.Model(&Product{}).Where("id = ?", id).Update("stock", 5).Error` |
| Delete by primary key | `db.Where("id = ?", id).Delete(&Product{}).Error` |

### Transactions

An order should reduce stock only if the order itself is saved. Put both writes in one `Transaction`. The update checks for available stock in the same statement that decrements it. If it affects no rows, the operation stops. If inserting the order fails, the stock change rolls back.

```go
func buyOne(db *gorm.DB, productID uint) error {
    return db.Transaction(func(tx *gorm.DB) error {
        result := tx.Model(&Product{}).
            Where("id = ? AND stock > 0", productID).
            UpdateColumn("stock", gorm.Expr("stock - 1"))
        if result.Error != nil {
            return result.Error
        }
        if result.RowsAffected == 0 {
            return errors.New("product unavailable")
        }
        return tx.Create(&Order{ProductID: productID}).Error
    })
}
```

Call `buyOne(conn.DB().WithContext(ctx), id)`. GORM commits when the callback returns `nil` and rolls back when it returns an error. Check the error returned by `Transaction` because the commit itself can fail.

**Calling `conn.DB()` inside a transaction takes you back to the pool.** For a native GORM transaction, bind `tx` with `mdb.Default.WithDB(ctx, tx)` inside the callback and pass the resulting context to the repositories.

### Concurrent transactions

Three goroutines can share the root handle returned by `conn.DB()` and each start a separate transaction. Each transaction holds one physical connection for its duration. When the pool reaches its limit, later transactions wait for a connection or return an error if their context is canceled or times out.

```go
func buyThree(ctx context.Context, db *gorm.DB, productID uint) error {
    var wg sync.WaitGroup
    var results [3]error
    for i := range results {
        wg.Go(func() {
            results[i] = buyOne(db.WithContext(ctx), productID)
        })
    }
    wg.Wait()
    return errors.Join(results[:]...)
}
```

The `WaitGroup` only waits for the three tasks to finish. Each transaction commits or rolls back independently. A failed order leaves previously committed orders intact. If all three orders must succeed together, write them sequentially in one transaction.

To try this with the [quick start](#quick-start), add `buyOne` and `buyThree` to `main.go`. Import `errors`, `sync`, and `gorm.io/gorm`. Insert this call just before `var saved Product`.

```go
if err := buyThree(context.Background(), db, p.ID); err != nil {
    panic(err)
}
```

Run `go run main.go` again. The stock level drops from `3` to `0`. The three goroutines start concurrently, but `MaxOpenConns` is 1 in this example, so the transactions run one at a time.

## Adding connections at runtime

Once you have a complete configuration, call `m.AddConn(ctx, group, name, cfg)` to open and register a dedicated pool. If your application loads every connection from a registry table, start with an empty manager using `mdb.New(ctx, nil)`.

Suppose `shop_02` runs on `cluster_1` and uses the same credentials, but needs its own connection limit. Use `WithDatabase` to copy the configuration and change only the database name and pool limit.

```go
func addShop(ctx context.Context, m *mdb.Manager, database string) (*mdb.Connection, error) {
    base, err := m.Conn("business", "cluster_1")
    if err != nil {
        return nil, err
    }
    cfg, err := base.WithDatabase(database)
    if err != nil {
        return nil, err
    }
    cfg.MaxOpenConns = 5
    return m.AddConn(ctx, "business", database, cfg)
}
```

- `WithDatabase` rewrites the DSN in a copy and preserves the pool settings. It leaves the original connection unchanged and opens no pool. Create the target database beforehand.
- Once `addShop(ctx, m, "shop_02")` succeeds, later requests can call `m.Conn("business", "shop_02")`. This application uses the database name as the connection name by convention.
- A duplicate name in the same group returns `ErrConnExists` and leaves the original connection in place. A failed attempt to open a new pool leaves no registration, so you can fix the configuration and retry.
- Opening a pool only queues behind the same connection name. When one database hangs, you can still look up and open other connections or close the manager. `ctx` limits the time spent queuing and opening, and has no effect on a pool once it is open. A canceled call returns immediately, and a connection that arrives late is closed.
- Each pool has its own limit, even when two pools use the same DSN. In a single application instance, 20 pools limited to 5 connections each can open up to 100 physical connections in total.

### Replacing a pool at runtime

When a named connection can change, call `AcquireConn` with the latest configuration for each request and release it when the request ends. `Conn` and `MustConn` return the current pool without extending its lifetime.

```go
conn, release, err := m.AcquireConn(ctx, "business", name, cfg)
if err != nil {
    return err
}
defer release()
return handle(ctx, conn.DB())
```

An unchanged configuration reuses the current pool. When it changes, the manager opens the replacement before publishing it. Concurrent calls with the same configuration open one pool and share the result. Canceling one call does not affect the others. The attempt is abandoned only when every caller has given up. If opening fails, the caller receives an error and the original pool stays registered. The next call can retry. Passing `mdb.ConnConfig{}` only looks up pools explicitly registered by `New` or `AddConn`.

For per-request registry lookups, use `m.ResolveConn(ctx, "business", lookup)` and release the pool the same way. Read the registry inside `lookup func() (string, mdb.ConnConfig, error)` and return the connection name, configuration and error. If another request replaced the named pool during the lookup and its configuration differs from the result, the manager repeats the lookup so a late result cannot undo the switch. The callback runs outside the lock and can run more than once. Keep it read-only.

The old pool stays open until its last user releases it. Calling `release` more than once is safe. Both pools have their own connection limits during the transition. Manager shutdown also defers closing pools that still have users until their final release.

## Multi-tenancy

Use the tenant's identity to look up an authorized target before choosing a connection. The number of tenants, databases, and pools can differ.

| Data layout | How to access it |
| --- | --- |
| Several tenants share a table | Use one connection and scope reads and writes by `tenant_id` in the application |
| Each database has its own pool | Look up the registered group and connection name, then follow the [single database](#single-database) example |
| Several databases share a pool | Pin a physical connection, then switch to the target database or schema |

### Switching databases in a shared pool

If you run `USE` and then query through `cluster.DB()`, the two statements can run on different physical connections. GORM's `Connection` callback pins one connection. **Pin the connection, call `Use`, then start a transaction if needed.**

```go
func buyInShop(ctx context.Context, m *mdb.Manager, database string, id uint) error {
    cluster, err := m.Conn("business", "cluster_1")
    if err != nil {
        return err
    }
    return cluster.DB().WithContext(ctx).Connection(func(pinned *gorm.DB) error {
        db, err := cluster.Use(pinned, database)
        if err != nil {
            return err
        }
        return buyOne(db, id)
    })
}
```

This example reuses `buyOne` from [Transactions](#transactions). For a simple lookup, replace `return buyOne(db, id)` with `var p Product` followed by `return db.Where("id = ?", id).First(&p).Error`.

| Operation | Pins a physical connection | Runs the whole callback in a transaction |
| --- | --- | --- |
| `db.WithContext(ctx)` | No | No callback |
| `db.Connection(fn)` | Yes | No |
| `db.Transaction(fn)` | Yes | Yes |

### Callback rules

1. **Select the target database every time you check out a connection from a shared pool.** A connection can retain the previous selection. Accessing application tables directly through `cluster.DB()` can read or write another tenant's data.
2. Pass the `pinned` handle from the same pool to `Use`. Return immediately if the switch fails. After a successful switch, use the returned `db` for all reads and writes. Inside a transaction, use only `tx`.
3. GORM returns the physical connection to the pool when the `Connection` callback ends. Keep `pinned`, the session returned by `Use`, and `tx` inside their respective callbacks. Do not pass them to other goroutines.

### Do not nest Use calls

Switching databases affects the entire session on that physical connection. Switching again changes the database seen by earlier handles too. To access another database, finish the current callback and make a separate `Connection` call.

Holding one connection while waiting for another from the same pool can exhaust the pool and cause a deadlock. Set request deadlines in production. If you use a database proxy, make sure all statements in the callback run in the same backend session.

### Registering a new database

Keep the mapping from tenant to group, connection name, and database name in your application's registry. Pass only names from an authorized mapping to `Use` and `WithDatabase`. Never pass a database name directly from a request.

- For a shared pool, update the mapping. The next request can use the existing pool to switch to the new database.
- For a dedicated pool, [add the connection](#adding-connections-at-runtime) on each application instance. `AddConn` updates only the current manager. Reload the registration after a restart.

## Checking and closing pools

`m.Ping(ctx)` checks the pools that `mdb.New` opened from the configuration. It skips pools opened at runtime with `AddConn`, `AcquireConn`, or `ResolveConn`: their failures affect only the requests that use them. To inspect one pool, call `pool, err := conn.DB().DB()`, check the error, then read `pool.Stats()`. The `InUse` field counts connections currently in use. The `WaitCount` field counts how many times callers have waited for a connection.

At shutdown, stop accepting new requests and wait for background work and in-flight requests to finish. Then call `m.Close()`. Repeated calls return the result of the first call. Leave the underlying `*sql.DB` open for the manager to close.

## Drivers

Register a driver with a blank import of `github.com/qq1060656096/drugox/mdb/<driver>`. The target of a switch depends on the driver.

| Driver | Target of `Use` | How `WithDatabase` changes the DSN |
| --- | --- | --- |
| [`mysql`](#mysql) | Database | Replaces the database name |
| [`postgres`](#postgresql) | Schema in the current database | Sets `search_path` |
| [`sqlserver`](#sql-server) | Database | Sets `database` |
| [`oracle`](#oracle) | Schema in the current service | Sets `CURRENT_SCHEMA` |
| [`sqlite`](#sqlite) | Unsupported | Unsupported |

### MySQL

A typical DSN is `user:password@tcp(localhost:3306)/shop_01?parseTime=true`. For a shared pool, you can omit the database name but keep the `/`. The driver quotes the name with backticks and runs `USE`.

### PostgreSQL

The driver accepts both URL and keyword/value DSNs. It quotes schema names exactly as supplied, preserving case. `Use` checks that the schema exists through `regnamespace` before setting `search_path`. Qualify tables in other schemas, as in `public.plans`. To access another database, open a separate pool with that database's DSN.

The driver turns on GORM's `QueryFields`: queries name each column of the model instead of using `SELECT *`, so every column in the model must exist in the table. Running instances therefore keep working when a migration adds a column. Handwritten `SELECT *` and `clause.Returning{}` without columns (`RETURNING *`) still fail. pgx caches statements per connection, so after a column is added each connection reports `cached plan must not change result type` once, and a transaction that hits it rolls back. Name the columns in handwritten SQL.

### SQL Server

The driver accepts URL, ADO, and ODBC connection strings. It runs `USE [database]` to switch databases. For inserts with `clause.OnConflict`, the driver checks the columns specified in `Columns` for conflicts.

Creating rows works on tables with an `AFTER INSERT` trigger, such as one for auditing, and still returns columns generated by the database, including identity values. SQL Server refuses to return results directly from an insert into such a table. When the driver receives that error, it returns them through a temporary table instead, at the cost of one more round trip per create. There are two exceptions:

- An `INSTEAD OF INSERT` trigger does the insert itself. The create succeeds, but the identity value cannot be read back and stays 0.
- With `XACT_ABORT` on (it is off by default), the create fails with `cannot insert into a table with triggers while XACT_ABORT is ON`, because the first error has already rolled back the transaction.

A server restart, a failover, or `KILL` closes idle connections in the pool. Before reusing a connection that has been idle for more than one second, the driver checks it and replaces it if it is closed, so requests do not fail because of it. Connections in constant use are not checked and need no extra round trip. A statement running at the moment of the disconnect still returns an error. `sql.Conn.Raw` gives you a wrapper that embeds `*mssql.Conn`, so it cannot be asserted to `*mssql.Conn` directly. Bulk inserts through `mssql.CopyIn` work as before.

When `ctx` expires, the driver asks the server to cancel and waits for it to confirm. Slow queries and lock waits are canceled on time, but if the network hangs (the connection stays open and no data arrives), no confirmation comes and the call never returns. Add `connection timeout` to the DSN (in seconds, unlimited by default), as in `sqlserver://...?database=shop&connection+timeout=300`. It limits each wait for data: when the network hangs, a call returns at most twice the `connection timeout` after `ctx` expires. A statement that runs longer than this is also cut off with `i/o timeout`, so set it above your slowest SQL, including statements in migrations such as building an index.

### Oracle

The driver uses godror and requires cgo at build time and Oracle Instant Client at runtime. A typical DSN is `user="app" password="secret" connectString="localhost:1521/FREEPDB1"`. The driver converts schema names to uppercase, so `shop_01` selects `SHOP_01`. Switching schemas grants no additional privileges. When using an OCI session pool, guard against reusing sessions that still have another tenant's schema selected.

Set `max_idle_conns` equal to `max_open_conns`. A connection returned beyond the idle limit is closed, so the next burst of requests has to log in again. Each Oracle connection has its own server process, and the listener rejects repeated logins under high concurrency with `ORA-12516`. Generated Oracle projects are already configured this way.

### SQLite

SQLite requires cgo. The parent directory of a database file must already exist. To open another file, call `AddConn` with a new DSN. With `:memory:`, each physical connection gets its own database. This is why the quick start sets `MaxOpenConns` to 1.

When several processes write to one file, a transaction that reads before writing can fail when it tries to upgrade its lock. Set `_txlock=immediate` in the DSN to request a write lock at the start of the transaction. Use `_busy_timeout` to limit how long SQLite waits.

Generated SQLite projects set `max_open_conns` to 1 so that connections in one process do not write at the same time. Reads share that single connection too. Until `Rows` is closed or the transaction ends, all other reads and writes, and `Ping`, have to wait. Do not write to a client while reading `Rows` or inside a transaction, because one slow client stalls the whole service. Query in batches by primary key and write each batch after reading it. If you must stream, raise `max_open_conns`; in WAL mode, reads do not block writes.

### Custom drivers

Implement [`mdb.Driver`](driver.go) and call `mdb.Register(name, driver)` in the driver package's `init` function. `Dialector` supplies the GORM dialect and should stop any database access during initialization when its `ctx` ends, `UseStatement` generates the SQL to switch targets, and `DSNWithDatabase` derives a DSN. Validate and escape target names according to the database's rules. Switching to a missing target should fail. Return `mdb.ErrUseNotSupported` for unsupported operations.

## Scope and limitations

- `mdb` has no default group or connection. A failed lookup never falls back to another database.
- `mdb` does not provision databases or manage migration targets. Your application handles tenant mappings, authorization, and data isolation within a shared database.
- A role never chooses a tenant or opens a pool. Applications decide which handle to bind.

## Error handling

Use checks such as `errors.Is(err, mdb.ErrConnNotFound)` to identify errors. Both `Ping` and `Close` continue through the remaining pools after a failure and return a combined error. Each failure includes the operation, group, and connection name. If GORM cannot resolve the underlying pool from its root handle, `Close` also tries to close the pool in the GORM configuration directly.

| Error | What to check |
| --- | --- |
| `ErrUnknownDriver` | Check the driver name and the blank import that registers it |
| `ErrDatabaseNotFound` | No handle was bound to the role |
| `ErrGroupNotFound` | No connections in the requested group |
| `ErrConnNotFound` | Check the group and connection names. For a dynamic connection, verify that registration succeeded |
| `ErrConnExists` | The group already has a connection with that name. The original connection remains available |
| `ErrClosed` | Check whether the manager has already shut down |
| `ErrInvalidConnection` | Pass the `Connection` callback argument from the same pool to `Use`. Root handles, transactions, connections from other pools, and `DryRun` sessions are invalid |
| `ErrUseNotSupported` | Check whether the driver supports switching targets or deriving a DSN |

### Duplicate keys

Enforce uniqueness with a unique index. When an insert or update fails, use `mdb.IsDuplicatedKey` to check whether it hit a primary key or unique index, then return your own business error. The code is the same for all five databases. It works without GORM's `TranslateError` and leaves the original error intact:

```go
var ErrOrderExists = errors.New("order: already exists")

type Order struct {
    ID uint
    No string `gorm:"size:64;uniqueIndex"`
}

func createOrder(ctx context.Context, order *Order) error {
    db, err := mdb.Default.DB(ctx)
    if err != nil {
        return err
    }
    if err := db.Create(order).Error; mdb.IsDuplicatedKey(db, err) {
        return ErrOrderExists
    } else if err != nil {
        return fmt.Errorf("order: create: %w", err)
    }
    return nil
}
```

- It does not tell you which index was hit. If a table has several unique indexes that need different errors, query by the business field afterwards.
- In PostgreSQL, a conflict makes the whole transaction unusable, and later statements fail with `current transaction is aborted`. To read the existing row, return the error so the transaction rolls back, then query with the outer context. Other databases undo only the failed statement, so the same code works for all of them.
- To skip a row that already exists, use `clause.OnConflict{Columns: ..., DoNothing: true}` and check `RowsAffected` to see whether it was inserted. This returns no error, and a PostgreSQL transaction stays usable.

## API reference

| Call | Returns | Purpose |
| --- | --- | --- |
| `mdb.Register(name, driver)` | Nothing | Register a driver. An empty name, a nil driver, or a duplicate name causes a panic |
| `cfg.Validate()` | `error` | Validate the configuration |
| `mdb.New(ctx, cfg, opts...)` | `*Manager, error` | Create a manager and open the configured pools |
| `mdb.IsDuplicatedKey(db, err)` | `bool` | Check whether an error is a primary key or unique index conflict |
| `mdb.WithLogger(l)` | `Option` | Set the SQL logger |
| `mdb.WithGormConfig(fn)` | `Option` | Customize the GORM configuration for each pool |
| `m.Default()` | `*Connection, error` | Look up the default connection |
| `m.MustDefault()` | `*Connection` | Get the default connection or panic |
| `m.Groups()` | `[]string` | Sorted group names |
| `m.Conns(group)` | `[]string, error` | Sorted names in the group |
| `d.WithDB(ctx, db)` | `context.Context` | Bind a handle to a role |
| `d.DB(ctx)` | `*gorm.DB, error` | Read the session or transaction |
| `d.Transaction(ctx, fn)` | `error` | Run a callback with a transaction context |
| `m.Conn(group, name)` | `*Connection, error` | Look up a registered connection |
| `m.MustConn(group, name)` | `*Connection` | Look up a required connection and panic on failure |
| `m.AddConn(ctx, group, name, cfg)` | `*Connection, error` | Open and register a dedicated pool |
| `m.AcquireConn(ctx, group, name, cfg)` | `*Connection, func(), error` | Acquire a pool by configuration and release it after use |
| `m.ResolveConn(ctx, group, lookup)` | `*Connection, func(), error` | Look up a pool, retry on a concurrent configuration change and release after use |
| `m.Ping(ctx)` | `error` | Check the pools opened from the configuration |
| `m.Close()` | `error` | Close all pools |
| `conn.DB()` | `*gorm.DB` | Get the shared GORM root handle |
| `conn.Use(pinned, name)` | `*gorm.DB, error` | Switch databases on a pinned connection |
| `conn.WithDatabase(name)` | `ConnConfig, error` | Derive a configuration for a specific database |

## Testing

Run the unit tests and race detector from the repository root. The integration tests read the environment variables below and skip drivers without a configured DSN. Use isolated test instances because the tests create and remove temporary databases or schemas.

```bash
go test -race ./mdb/...
go test -race -tags integration -count=1 ./mdb/...
```

| Driver | Environment variable | Required privileges |
| --- | --- | --- |
| MySQL | `DRUGOX_TEST_MYSQL_DSN` | Create and drop databases |
| PostgreSQL | `DRUGOX_TEST_POSTGRES_DSN` | Create and drop schemas |
| SQL Server | `DRUGOX_TEST_SQLSERVER_DSN` | Create and drop databases |
| Oracle | `DRUGOX_TEST_ORACLE_DSN` | Create and drop users, create tables in their schemas, and read and write those tables |

The [examples](example_test.go) show how to open pools, derive configurations, and switch databases. The [shared integration tests](internal/mdbtest/mdbtest.go) cover concurrent switching, reads after writes, transaction rollbacks, dedicated pools derived from existing configurations, and insert conflicts.
