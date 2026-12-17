# mdb

[简体中文](README.md) | English

The `mdb` package manages database connection pools on top of [gorm](https://gorm.io), organized as "group → connection". Each connection has its own connection pool. Multiple tenant databases on the same database instance can share one pool, and `Use` switches to a tenant database for the duration of a callback.

```go
import "github.com/qq1060656096/drugox/mdb"
```

A pool is a plain `*gorm.DB`, so business code uses gorm as usual. Drivers are registered the same way as in `database/sql`: this package imports no driver, and the application blank-imports the ones it needs. Five drivers are built in:

| Driver | Package | gorm driver | What `Use` switches | cgo |
| --- | --- | --- | --- | --- |
| `mysql` | `mdb/mysql` | `gorm.io/driver/mysql` | database (`USE`) | not required |
| `postgres` | `mdb/postgres` | `gorm.io/driver/postgres` (pgx) | schema (`search_path`) | not required |
| `sqlserver` | `mdb/sqlserver` | `gorm.io/driver/sqlserver` | database (`USE`) | not required |
| `oracle` | `mdb/oracle` | `github.com/oracle-samples/gorm-oracle` (godror) | schema (`CURRENT_SCHEMA`) | required; Oracle Instant Client must also be installed |
| `sqlite` | `mdb/sqlite` | `gorm.io/driver/sqlite` (go-sqlite3) | not supported; single-database use only | required |

In the text below, "database" means whatever `Use` can switch to on one connection: a database for MySQL and SQL Server, a schema for PostgreSQL and Oracle. See [Drivers](#drivers) for driver details.

## Features

- **`default` group, `default` connection by convention**: a single database uses `database.default.default`; add other groups and connections as needed (such as `business` for multi-tenancy). A missing one is an error rather than a fallback to another group.
- **Tenants share connection pools**: all tenant databases on one database instance share one pool. `Use` borrows a dedicated connection, switches it to the target database, calls the callback, and returns the connection afterward.
- **Switch databases by changing config only**: MySQL, PostgreSQL, SQL Server, Oracle, and SQLite share one API, and the driver generates the switch statement.
- **Only allowlisted databases**: `Use` accepts only the databases in the configured `db_names` and those registered at runtime with `AddDatabase`. Any other name is an error and is never put into SQL.
- **No cross-database leaks**: every borrow switches the database again, even if the connection is "already on it". Read-after-write and transactions inside a callback stay on the dedicated connection.
- **Accidental nesting fails fast**: calling `Use` with the callback's ctx inside a callback returns `ErrNestedUse` immediately, instead of the pool waiting on itself until timeout.
- **Migrations get a target list**: `Targets` lists every database a group has to process, and `TargetDSN` gives the DSN that connects directly to each one.
- **All config errors at once**: all configuration errors are returned together with `errors.Join`, each with its config path.

## Quick start

`config.yaml`:

```yaml
database:
  default:                        # group name
    default:                      # connection name
      driver: mysql
      dsn: "${DB_DEFAULT_DSN}"    # includes the database name
      max_idle_conns: 10
      max_open_conns: 100
      conn_max_lifetime: 3600     # seconds
  business:
    cluster_1:                    # one MySQL instance
      driver: mysql
      dsn: "${DB_CLUSTER1_DSN}"   # no database name
      max_idle_conns: 100
      max_open_conns: 100
      conn_max_lifetime: 3600
      db_names: [tenant_1, tenant_2, tenant_3]
```

`.env`:

```dotenv
DB_DEFAULT_DSN=root:secret@tcp(127.0.0.1:3306)/shop?parseTime=true
DB_CLUSTER1_DSN=root:secret@tcp(10.0.0.1:3306)/?parseTime=true
```

Code:

```go
import (
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // a blank import registers the driver
	"github.com/qq1060656096/drugox/mlog"
)

func newDB(src *mconfig.Source, l *mlog.Logger) (*mdb.Manager, error) {
	var cfg mdb.Config
	if err := src.Decode("database", &cfg); err != nil {
		return nil, err
	}
	return mdb.New(cfg, mdb.WithLogger(l.Channel("database"))) // New validates the config first
}
```

Usage:

```go
m, err := newDB(src, logger)
if err != nil {
	return err
}
defer m.Close()

// single database: use the pool directly
db := m.MustDefault() // the default connection of the default group; get it once during startup wiring, then reuse
var u User
err = db.WithContext(ctx).First(&u, id).Error

// multi-tenant: switch to the tenant database for the callback; use only tx inside
ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
defer cancel()
err = m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
	return tx.Create(&order).Error
})
```

A `Manager` is safe for concurrent use.

## Configuration

```go
type Config map[string]map[string]ConnConfig // group name → connection name → connection config

type ConnConfig struct {
	Driver          string   `mapstructure:"driver"`
	DSN             string   `mapstructure:"dsn"`
	MaxIdleConns    int      `mapstructure:"max_idle_conns"`
	MaxOpenConns    int      `mapstructure:"max_open_conns"`
	ConnMaxLifetime int      `mapstructure:"conn_max_lifetime"`
	ConnMaxIdleTime int      `mapstructure:"conn_max_idle_time"`
	DBNames         []string `mapstructure:"db_names"`
}
```

| Field | Description |
| --- | --- |
| `<group>`, `<connection>` | Lowercase letters, digits, and underscores only; you choose the names |
| `driver` | Required. Driver name; the driver must be registered (that is, its package blank-imported) |
| `dsn` | Required. Connection string; the format depends on the driver. Usually has no database name when `db_names` is set |
| `max_idle_conns` | Maximum idle connections; 0 or omitted uses the `database/sql` default of 2 |
| `max_open_conns` | Maximum open connections, a limit for the whole pool; 0 or omitted means unlimited, see [max_open_conns](#max_open_conns) |
| `conn_max_lifetime` | Maximum connection lifetime in seconds; 0 or omitted means unlimited |
| `conn_max_idle_time` | Maximum connection idle time in seconds; 0 or omitted means unlimited |
| `db_names` | Databases on this connection that `Use` can switch to (schema names for PostgreSQL and Oracle), see [Multi-tenancy](#multi-tenancy); not allowed on sqlite connections |

- A database name may contain only letters, digits, and underscores, up to 64 characters; a driver may add its own limits (for example, PostgreSQL allows at most 63 bytes). Within one group, a database name may appear only once (on any connection), so `Use` can find the connection from just the group and database name. Different groups may use the same database name.
- Numbers must not be negative. Only parameters greater than 0 are applied; 0 keeps the `database/sql` default.
- The underlying viper lowercases keys, so group and connection names written in uppercase in the config file become lowercase. Database names in `db_names` are values and stay as written.

`Config.Validate` validates names, `driver`, `dsn`, numbers, and database names. All errors are returned at once, each with its config path:

```text
database.Default: mdb: invalid name
database.Default.default.driver: mdb: unknown driver "postgres"
database.business.cluster_2.dsn: required
database.business.cluster_2.db_names[0]: mdb: duplicate database "tenant_1" (already in cluster_1)
database.business.pg_1.db_names[0]: mdb: invalid name "...": postgres: schema name longer than 63 bytes
database.local.default.db_names: mdb: use not supported by driver "sqlite"
```

In the second line above, the `postgres` driver is not registered because `mdb/postgres` was not blank-imported.

`New` calls `Validate` first. `Config` implements `mconfig.Validator`, so you can also validate it with `mconfig.Validate` together with the configs of other components and get every component's errors at once.

After validation passes, `New` opens a pool for each connection in group-name, connection-name order. gorm pings the database when opening, so `New` fails if the database is unreachable, for example `mdb: open default.default: dial tcp 127.0.0.1:3306: connect: connection refused`. If a connection fails to open, `New` closes the pools it already opened before returning.

## Single database

For a connection whose DSN includes the database name, get the pool with `Conn`. By convention a single database uses the default connection of the default group, and `Default` and `MustDefault` are shorthands for it:

```go
db, err := m.Conn("default", "default") // same as m.Default()
if errors.Is(err, mdb.ErrConnNotFound) {
	// the default group has no connection named default
}

db = m.MustDefault() // same as m.MustConn("default", "default"); panics on error, use only during startup wiring
```

- The same connection always returns the same `*gorm.DB`. Get it once during startup wiring and reuse it.
- `Groups()` returns all group names and `Conns(group)` returns all connection names in a group, both sorted.
- `Ping(ctx)` pings every pool in turn and can be used in health checks. All errors are returned at once, such as `mdb: ping default.default: ...`.
- `Close()` closes all pools in reverse order of opening and is safe to call multiple times.

## Multi-tenancy

All tenant databases on one database instance share one pool (the DSN has no database name), and `db_names` lists the databases on that instance. `Use` borrows a dedicated connection from the pool, runs the driver's switch statement (for MySQL, `` USE `name` ``; see [Drivers](#drivers) for each driver), calls the callback on that connection, and returns it afterward:

```go
ctx, cancel := context.WithTimeout(ctx, 5*time.Second) // always set a deadline
defer cancel()

err := m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
	return tx.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		return tx.Model(&Stock{}).Where("id = ?", order.StockID).
			Update("qty", gorm.Expr("qty - ?", order.Qty)).Error
	})
})
```

| Situation | Result |
| --- | --- |
| The group does not exist | Returns `ErrGroupNotFound`; no connection is borrowed |
| The database is not in the group's allowlist | Returns `ErrDatabaseNotFound`; no connection is borrowed and no switch happens |
| No connection can be borrowed (ctx done, pool closed) | Returns the `database/sql` error as is, such as `context.DeadlineExceeded` or `sql: database is closed`; the callback is not called |
| The switch fails (for example, the database was dropped) | Returns `mdb: use business.tenant_1: ...`; the callback is not called |
| The callback returns an error | Returned as is, not wrapped |
| The callback panics | The connection is still returned and the panic continues upward |
| The ctx comes from the callback of an in-progress `Use` | Returns `ErrNestedUse`, see [Do not nest Use](#do-not-nest-use) |

- Every borrow switches the database first, even if the connection is "already on it": a connection's current database is whatever its previous user left.
- The driver generates the switch statement and escapes the database name. A name outside the allowlist is never put into SQL.
- The `tx` passed to the callback is a new session on the dedicated connection, so read-after-write and transactions stay on that connection.
- ctx governs borrowing the connection and every statement in the callback. When the pool is full, `Use` queues for a connection until ctx is done.

Mapping a tenant ID to a database name is up to the application; this package does not handle it. For example, build the name from the tenant ID identified by the `mtenant` package (tenant IDs may contain `-`, `.`, `@` and more, database names may not, so check, convert or look it up yourself):

```go
id, err := mtenant.ID(ctx) // mtenant.ErrNotFound without a tenant
if err != nil {
	return err
}
err := m.Use(ctx, "business", tenantDB(id), fn) // tenantDB is implemented by the application
```

### Registering new databases

After a new tenant is provisioned, register its database on a connection with `AddDatabase`, and then you can `Use` it:

```go
err := m.AddDatabase("business", "cluster_1", "tenant_4")
```

- It only registers the name. It does not create the database or check that it exists; if the database does not exist, `Use` fails at the switch step.
- If the driver does not support switching (sqlite), it returns `ErrUseNotSupported`. If the driver rejects the name (for example, a PostgreSQL name over 63 bytes), it returns `ErrInvalidName`.
- The connection must exist. The name rules are the same as for `db_names`. If the name is already registered in the group (from config or at runtime, on any connection), it returns `ErrDuplicateDatabase`, such as `mdb: duplicate database "tenant_1": already in business.cluster_1`.
- It is safe to call concurrently, including alongside `Use`.
- It changes only the current process's memory: after a restart, or with multiple instances, each process must register on its own. Typically you read all database names from the tenant table at startup and register them one by one, then notify every instance when a new tenant is provisioned.

### Rules for callbacks

During `Use`, the callback holds a connection exclusively, and that connection sits on the target database. Inside the callback:

- **Run statements only through the `tx` parameter.** Using an outer `*gorm.DB` (such as the return value of `Conn`) takes an arbitrary connection from the pool, which may be sitting on another tenant's database.
- You can use `tx.Transaction(...)` normally; the transaction runs on that dedicated connection.
- Do not create `tx.Session(&gorm.Session{PrepareStmt: true})` on `tx`; it leaves the dedicated connection. Enabling `gorm.Config{PrepareStmt: true}` globally (with `WithGormConfig`) is fine.
- Do not let `tx` escape the callback, including to goroutines that keep running after it returns: using it afterward fails with `sql.ErrConnDone`.
- Do not do slow work (HTTP calls, long computations, and so on): the connection is held and other requests have to queue.
- Do not modify session state: `SET` session variables, user variables, temporary tables, `LOCK TABLES`, and so on stay on the connection and carry over to the next borrower. The next borrow only switches the database again; it does not reset other session state (SQL Server is an exception, see [Risks of using the pool directly](#risks-of-using-the-pool-directly)).
- Do not call `Use` again; see the next section.

### Do not nest Use

Calling `Use` inside a callback (for another database or the same one) borrows another connection. Each level holds one more connection, so with a small pool or high concurrency all requests wait on each other until ctx times out, or forever if ctx has no deadline. If you need two databases, call `Use` twice in sequence:

```go
err := m.Use(ctx, "business", a, func(tx *gorm.DB) error { ... })
if err != nil {
	return err
}
err = m.Use(ctx, "business", b, func(tx *gorm.DB) error { ... })
```

`Use` marks the ctx of the `tx` it passes to the callback (`tx.Statement.Context`). A nested `Use` that receives a marked ctx (including contexts derived from it and the ctx of a transaction inside the callback) returns `ErrNestedUse` immediately. So pass `tx.Statement.Context` down inside a callback, and accidental nesting shows up right away:

```go
err := m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
	return svc.Do(tx.Statement.Context, tx) // if svc calls Use again, it returns ErrNestedUse immediately
})
```

This detection only works when the ctx comes from the callback. Calling `Use` inside the callback with the outer ctx is not detected and still holds an extra connection, so callers must pass a ctx with a deadline. The mark is invalidated after `Use` returns, so a ctx saved from the callback can be used normally afterward.

### Risks of using the pool directly

For a connection with `db_names`, `Conn` still returns the pool, and whether to use `Use` is up to you. But the database switch is session state and is not restored when the connection is returned: running SQL without a database name directly on this pool may read or write any tenant's database, depending on who used that connection last. With only one or two connections in development it may be "accidentally correct" and then leak across databases in production.

| Driver | Using the pool directly after `Use` |
| --- | --- |
| `mysql` | Stays on the database of the last `USE`; a connection never used returns `1046 No database selected` |
| `postgres` | `search_path` stays on the last schema |
| `sqlserver` | go-mssqldb resets the session when it reuses a connection, returning to the login account's default database (`database` in the DSN) |
| `oracle` | Not verified on a real database; `CURRENT_SCHEMA` is session state and is expected to stay on the last schema, as with PostgreSQL |

Using such a pool directly is only suitable for statements that do not depend on the database, such as the health check's `SELECT 1`.

### max_open_conns

- All tenant databases on one instance share one pool, so `max_open_conns` is a limit for the whole instance, not per database.
- Set it explicitly to a value greater than 0. 0 means unlimited: nested `Use` or slow callbacks keep creating connections until they hit the database's maximum (such as MySQL's `max_connections`). A connection is held exclusively during `Use`, so estimate it as "concurrent `Use` calls × callback hold time".
- With correct (non-nested) use, `max_open_conns: 1` neither deadlocks nor leaks across databases; requests just queue.
- Keep `max_idle_conns` close to `max_open_conns`; otherwise, under high concurrency, returned connections are closed and then recreated.

### Verified scope

The switching approach has been verified with integration tests (switching, transactions, read-after-write, nested-use detection, and 500 random switches without leaks on pools of 1 and 2 connections) on these combinations:

| Driver | Verified version |
| --- | --- |
| `mysql` | MySQL 9.7 + go-sql-driver/mysql v1.11.0 |
| `postgres` | PostgreSQL 18 + pgx v5.10.0 |
| `sqlserver` | SQL Server 2022 + go-mssqldb v1.9.6 |
| `oracle` | Unit tests only; integration tests are written but have not been run on a real Oracle |

MariaDB, other versions, and middleware that reuses or multiplexes backend connections, such as ProxySQL and PgBouncer, are not verified. PgBouncer's transaction and statement pool modes do not keep session state, so the `search_path` set by `Use` is lost; do not use them.

## Migrations

To run the project's SQL migration files group by group, use [mmigrate](../mmigrate/README.en.md): it lists the targets with `Targets` and runs on the pinned connection that `Use` lends (`Conn` for a connection with no registered databases).

When you write migrations yourself, you can also skip `Use` and open a separate connection to each target database. `Targets` returns the targets a group has to process, and `TargetDSN` returns the DSN that connects directly to a target:

```go
targets, err := m.Targets("business")
if err != nil {
	return err
}
for _, t := range targets {
	dsn, err := m.TargetDSN(t)
	if err != nil {
		return err
	}
	if err := migrate(dsn); err != nil {
		return fmt.Errorf("migrate %s.%s.%s: %w", t.Group, t.Conn, t.Database, err)
	}
}
```

`migrate` is implemented by the application, for example with gorm's `AutoMigrate`:

```go
import gormmysql "gorm.io/driver/mysql"

func migrate(dsn string) error {
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	return db.AutoMigrate(&Order{}, &Stock{})
}
```

```go
type Target struct {
	Group    string // group name
	Conn     string // connection name
	Database string // database name; empty means the database in the connection's DSN
}
```

- A connection with registered databases (`db_names` or `AddDatabase`) yields one target per database. A connection with none yields one target with an empty `Database`.
- Sorted by connection name, then database name. Databases registered at runtime with `AddDatabase` are included.
- `TargetDSN`: when `Database` is empty it returns the connection's original DSN; otherwise the driver swaps in the target database and leaves other parameters unchanged. `Database` must be registered on the `Conn` connection, otherwise it returns `ErrDatabaseNotFound`.

## Logging and gorm configuration

```go
m, err := mdb.New(cfg,
	mdb.WithLogger(logger.Channel("database")),
	mdb.WithGormConfig(func(c *gorm.Config) {
		c.PrepareStmt = true
		c.SkipDefaultTransaction = true
	}),
)
```

| Option | Description |
| --- | --- |
| `WithLogger(l)` | gorm logs go to `l` (a `*slog.Logger`, such as the return value of `mlog.Logger.Channel`): only warn and above and slow queries over 200ms are logged, and `ErrRecordNotFound` is ignored. When unset or nil, `slog.Default()` is used |
| `WithGormConfig(fn)` | Modifies each connection's `*gorm.Config` before it is opened. Each connection has its own config, and `fn` is called once per connection; `Logger` is already set when `fn` runs, so `fn` can override it. Multiple uses are called in order; nil is ignored |

## Drivers

Blank-import the driver packages you need and put the driver name in `driver` in the config. Each driver package exports `Name` (the registered name) and `Driver`, which implements `mdb.Driver`.

### mysql

```go
import _ "github.com/qq1060656096/drugox/mdb/mysql"
```

- The DSN uses the [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql#dsn-data-source-name) format, such as `root:secret@tcp(127.0.0.1:3306)/shop?parseTime=true`. Add `parseTime=true` when models have `time.Time` fields.
- The switch statement is `` USE `name` ``, with backticks in the name doubled.
- `TargetDSN` parses the DSN and changes only the database name; other parameters (`parseTime` and so on) stay unchanged.

### postgres

```go
import _ "github.com/qq1060656096/drugox/mdb/postgres"
```

PostgreSQL cannot switch databases on one connection, so each tenant is a schema in the same database, and `db_names` holds schema names:

```yaml
database:
  business:
    pg_1:
      driver: postgres
      dsn: "postgres://app:${PG_PASSWORD}@10.0.0.2:5432/saas?sslmode=disable" # connect to the database that holds the tenant schemas
      max_open_conns: 50
      db_names: [tenant_1, tenant_2]
```

- The DSN uses pgx's format, either a URL (`postgres://...`) or keyword/value (`host=... dbname=...`).
- The switch statement is `SELECT set_config('search_path', '"tenant_1"'::regnamespace::text, false)`, which sets `search_path` to this one schema. The `regnamespace` cast makes a missing schema an error (`SET search_path` to a nonexistent schema does not fail).
- `search_path` contains only the tenant schema, not `public`: a table missing from the tenant schema fails with `relation does not exist` rather than reading a same-named table in `public`. To use tables or functions in `public`, use the full name, such as `public.plans`.
- Schema names are used as is (double-quoted, case-sensitive). Unquoted schemas created in PostgreSQL are lowercase, so write `db_names` in lowercase too. A schema name is at most 63 bytes, which `Validate` checks.
- `TargetDSN` adds a `search_path` parameter to the DSN, so the current schema after connecting is the target schema and `AutoMigrate` creates tables in it. It returns an error when the DSN cannot be parsed or its ending would swallow the added parameter (for example an unquoted empty value such as `password=` at the end), instead of silently connecting to another schema.
- pgx caches prepared statements per connection. When tenant schemas have different table structures (for example, mid-migration), the same SQL on a different schema can return different result columns, and PostgreSQL fails with `cached plan must not change result type`. During migrations, change all tenant schemas together where possible, or add `default_query_exec_mode=exec` to the DSN to disable the statement cache.

### sqlserver

```go
import _ "github.com/qq1060656096/drugox/mdb/sqlserver"
```

- The DSN uses the [go-mssqldb](https://github.com/microsoft/go-mssqldb#connection-parameters-and-dsn) format: URL (`sqlserver://sa:secret@10.0.0.3:1433?encrypt=disable`), ADO (`server=...;user id=...`), or ODBC (`odbc:server=...`). A multi-tenant connection's DSN omits `database`, so after login it is on the account's default database.
- The switch statement is `USE [name]`, with `]` in the name doubled; database names are at most 128 characters.
- `TargetDSN` sets the DSN's `database` parameter and leaves other parameters unchanged. It returns an error when an unclosed quote in the DSN keeps the database name from taking effect, instead of silently connecting to another database.
- go-mssqldb resets the session (`sp_reset_connection`) when it reuses a connection, so a returned connection goes back to the default database and does not stay on a tenant database.

### oracle

```go
import _ "github.com/qq1060656096/drugox/mdb/oracle"
```

Oracle also uses one schema per tenant (that is, one user), and `db_names` holds schema names:

```yaml
database:
  business:
    ora_1:
      driver: oracle
      dsn: 'user="app" password="${ORA_PASSWORD}" connectString="10.0.0.4:1521/ORCLPDB1"'
      max_open_conns: 50
      db_names: [tenant_1, tenant_2]   # map to schemas TENANT_1 and TENANT_2
```

- It uses [gorm-oracle](https://github.com/oracle-samples/gorm-oracle), the driver recommended in the gorm docs, built on [godror](https://github.com/godror/godror). **It requires cgo** (it does not compile with `CGO_ENABLED=0`), and [Oracle Instant Client](https://www.oracle.com/database/technologies/instant-client.html) must be installed on the machine that runs it. On macOS, set the Instant Client directory with `libDir="..."` in the DSN.
- The DSN uses godror's format, such as `user="app" password="..." connectString="host:1521/service"`; `oracle://app:secret@host:1521/service` also works.
- The switch statement is `ALTER SESSION SET CURRENT_SCHEMA = "TENANT_1"`. Schema names are uppercased following Oracle's rule for unquoted identifiers, so `tenant_1` in `db_names` maps to the user `TENANT_1`. Names must not contain double quotes and are at most 128 bytes.
- It only changes the current schema, not the login user: permissions remain those of the user in the DSN, which needs access to the tables in each tenant schema (such as `SELECT ANY TABLE`, or grants one by one).
- `TargetDSN` adds `alterSession="CURRENT_SCHEMA=..."` to the DSN, so godror sets the current schema on connect; any existing `CURRENT_SCHEMA` setting in the DSN is replaced.
- Table and column names are not quoted (gorm-oracle's `SkipQuoteIdentifiers`), so Oracle matches them in uppercase and, like the other databases, ignores case: create tables with unquoted names, and gorm models as well as hand-written conditions and SQL such as `Where("status = ?")` read the same on every database. Names must not be Oracle reserved words (such as `level`, `size`, `comment`, `date`, `user`).
- By default godror creates a separate session per connection (`standaloneConnection=1`), like the other drivers. If you enable the OCI session pool in the DSN (`standaloneConnection=0`), all pools with the same user and connectString share sessions, and the `CURRENT_SCHEMA` set by `Use` may leak into another pool. Do not configure multi-tenant connections this way.
- The switching approach has not been verified on a real Oracle; see [Verified scope](#verified-scope).

### sqlite

```go
import _ "github.com/qq1060656096/drugox/mdb/sqlite"
```

```yaml
database:
  local:
    default:
      driver: sqlite
      dsn: "runtime/app.db?_journal_mode=WAL&_busy_timeout=5000"
      max_open_conns: 4
```

- In SQLite one file is one database and cannot be switched: `Validate` fails if a sqlite connection sets `db_names`, `AddDatabase` returns `ErrUseNotSupported`, and you can only use it as a single database through `Conn`.
- It is built on gorm's official `gorm.io/driver/sqlite` ([go-sqlite3](https://github.com/mattn/go-sqlite3)) and **requires cgo**: it compiles with `CGO_ENABLED=0`, but opening a connection fails.
- The DSN is a file path and may carry go-sqlite3 parameters. When several connections write at once, enable WAL and `_busy_timeout`; otherwise `database is locked` is common.
- With `:memory:` each connection is a separate empty database, so with several connections in the pool data comes and goes. For an in-memory database, use `file::memory:?cache=shared` or `max_open_conns: 1`.
- `New` fails if the directory does not exist; go-sqlite3 creates files but not directories. The error names the directory and the file, such as `mdb: open local.default: sqlite: directory "runtime" of database file "runtime/app.db" does not exist`; when you copy the binary and the config to a new directory, create `runtime/` first.

## Writing a driver

A driver implements `Driver` and registers itself with `Register` in the driver package's `init()`:

```go
type Driver interface {
	// Dialector creates the gorm Dialector from dsn; New uses it to open the pool
	Dialector(dsn string) gorm.Dialector
	// DSNWithDatabase returns a DSN that connects directly to database; TargetDSN uses it
	DSNWithDatabase(dsn, database string) (string, error)
	// UseStatement returns the statement that switches to database. It must escape the name itself, and must fail if the database does not exist
	UseStatement(database string) (string, error)
}
```

```go
package mydriver

import "github.com/qq1060656096/drugox/mdb"

func init() {
	mdb.Register("mydriver", Driver{})
}
```

- After the application blank-imports the driver package, `driver: mydriver` works in the config.
- Although database names have already passed the allowlist and character checks, `UseStatement` must still escape them itself and not rely on the caller.
- The switch statement must fail when the database does not exist, so `Use` can detect it before calling the callback. PostgreSQL's `SET search_path` does not fail, which is why the postgres driver uses a `regnamespace` cast instead.
- `Validate` and `AddDatabase` also call `UseStatement` to check names: returning `ErrUseNotSupported` (it may be wrapped) means the driver does not support switching, so connections of this driver cannot set `db_names`; any other error means the driver rejects the name, and it is wrapped as `ErrInvalidName`. So `UseStatement` must have no side effects.
- A driver that does not support switching should also return `ErrUseNotSupported` from `DSNWithDatabase`; `TargetDSN` does not call it for such connections.
- `Register` panics on a duplicate name or a nil driver, like `database/sql.Register`. `Drivers()` returns the registered driver names.
- A driver's integration tests can use the shared suite in `internal/mdbtest`; see [Testing](#testing).

## Not provided

| Not implemented | Reason and alternative |
| --- | --- |
| Read/write splitting (replicas) | Not supported yet; later a `replicas` list (replica list) will be added under a connection, and the group and connection levels will not change |
| Falling back to `default` or another group when a group is not found | A fallback would silently send business reads and writes to another database; a missing group is an error |
| Creating databases, checking whether a database exists | `AddDatabase` only registers the name; creating the database is the job of the tenant provisioning flow |
| Mapping tenant IDs to database names | Up to the application, see [Multi-tenancy](#multi-tenancy) |
| Resetting session state when a connection is returned | Only the database switch on the next borrow is guaranteed; do not modify session state in callbacks, see [Rules for callbacks](#rules-for-callbacks) |

## Error handling

| Error | When |
| --- | --- |
| `ErrGroupNotFound` | The group does not exist (`Conn`, `Default`, `Conns`, `Use`, `AddDatabase`, `Targets`, `TargetDSN`) |
| `ErrConnNotFound` | The group has no such connection (`Conn`, `Default`, `AddDatabase`, `TargetDSN`) |
| `ErrDatabaseNotFound` | The database is not in the group's allowlist (`Use`), or is not registered on the given connection (`TargetDSN`) |
| `ErrDuplicateDatabase` | The same database name is registered twice in one group (`Validate`, `AddDatabase`) |
| `ErrInvalidName` | A group, connection, or database name is invalid, or the driver rejects the database name (`Validate`, `AddDatabase`) |
| `ErrUnknownDriver` | The connection's driver is not registered, usually because the driver package was not blank-imported |
| `ErrNestedUse` | `Use` was called again with the callback's ctx inside a `Use` callback |
| `ErrUseNotSupported` | A connection whose driver does not support switching (sqlite) sets `db_names` (`Validate`), or `AddDatabase` is called on it |

All of them may be returned wrapped; check with `errors.Is`:

```go
err := m.Use(ctx, "business", db, fn)
if errors.Is(err, mdb.ErrDatabaseNotFound) {
	// the database is not registered: missing in the config, or the new tenant has not been added with AddDatabase yet
}
```

Other errors produced by this package start with `mdb:` and include the connection path, such as `mdb: open default.default: ...`, `mdb: use business.tenant_1: ...`, and `mdb: ping business.cluster_1: ...`. Errors returned by a `Use` callback and `database/sql` errors from borrowing a connection in `Use` are returned as is; errors from running statements through a `*gorm.DB` come from gorm and the driver.

Check `Error` before `RowsAffected`: after an error, `RowsAffected` is not the number of rows written. For example, `CreateInBatches` with several batches runs in one transaction; when a batch fails everything is rolled back and no row is written, yet `RowsAffected` is the sum of the batches before the failure. With the default transaction turned off (`SkipDefaultTransaction`), the batches before the failure have been written. Query again to learn how many rows are in the database:

```go
res := db.WithContext(ctx).CreateInBatches(items, 100)
if res.Error != nil {
	return res.Error // do not take res.RowsAffected as the number of rows written
}
```

## API overview

| Name | Description |
| --- | --- |
| `New(cfg, opts...) (*Manager, error)` | Validates the config and opens a pool for each connection in group-name, connection-name order |
| `WithLogger(l)`, `WithGormConfig(fn)` | Options for `New`, see [Logging and gorm configuration](#logging-and-gorm-configuration) |
| `(Config).Validate() error` | Validates the config; all errors are returned at once |
| `(*Manager).Conn(group, name) (*gorm.DB, error)` | Returns the pool; the same connection always returns the same instance |
| `(*Manager).MustConn(group, name) *gorm.DB` | Same as `Conn` but panics on error; use only during startup wiring |
| `(*Manager).Default() (*gorm.DB, error)` | The pool of the single-database convention, i.e. `Conn("default", "default")` |
| `(*Manager).MustDefault() *gorm.DB` | Same as `Default` but panics on error; use only during startup wiring |
| `(*Manager).Use(ctx, group, database, fn) error` | Borrows a dedicated connection, switches it to `database`, and calls `fn` on it |
| `(*Manager).AddDatabase(group, conn, database) error` | Registers a database on a connection at runtime |
| `(*Manager).Targets(group) ([]Target, error)` | The target databases a group has to process, for migrations |
| `(*Manager).TargetDSN(t) (string, error)` | The DSN that connects directly to a target database |
| `(*Manager).Groups() []string` | Sorted group names |
| `(*Manager).Conns(group) ([]string, error)` | Sorted connection names |
| `(*Manager).Ping(ctx) error` | Pings every pool in turn; all errors are returned at once |
| `(*Manager).Close() error` | Closes all pools in reverse order of opening; safe to call multiple times |
| `Register(name, d)` | Registers a driver; call it in the driver package's `init()` |
| `Drivers() []string` | Sorted registered driver names |
| `Driver` | For writing drivers, see [Writing a driver](#writing-a-driver) |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mdb
```

## Testing

```bash
go test ./mdb/...
```

- The `mdb` package's unit tests use a fake driver that does not connect when opened, so no real database is needed. `ExampleConfig_Validate` in `example_test.go` has `// Output:` and runs as a test; `ExampleNew` and `ExampleManager_Use` need MySQL and are only compiled, not run.
- Each driver package's unit tests check the escaping of switch statements and that other parameters stay unchanged after the database is swapped in various DSN formats. The sqlite unit tests create a real temporary database file.
- `mdb/sqlite` and `mdb/oracle` need cgo: with `CGO_ENABLED=0`, oracle does not compile and the sqlite tests fail.

Behavior such as `Use` switching, transactions, no leaks under concurrency, and nested-use detection must be verified against real databases. Every driver's integration tests use the same suite in `internal/mdbtest` and are skipped when the corresponding environment variable is not set:

| Driver | Environment variable | DSN example | Account privileges |
| --- | --- | --- | --- |
| `mysql` | `DRUGOX_TEST_MYSQL_DSN` | `root:secret@tcp(127.0.0.1:3306)/?parseTime=true` | create and drop databases (MySQL 8.0 or later) |
| `postgres` | `DRUGOX_TEST_POSTGRES_DSN` | `postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable` | create and drop schemas |
| `sqlserver` | `DRUGOX_TEST_SQLSERVER_DSN` | `sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable` | create and drop databases |
| `oracle` | `DRUGOX_TEST_ORACLE_DSN` | `user="system" password="secret" connectString="127.0.0.1:1521/FREEPDB1"` | create and drop users (one user per tenant) |

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/?parseTime=true' \
DRUGOX_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable' \
go test -race -tags integration ./mdb/...
```

- The DSN has no database name. Each test creates its own database (or schema, or user) with a name like `drugox_mdb_1a2b3c4d` and drops it afterward.
- The concurrency case runs 50 goroutines, each switching databases randomly 500 times on pools of 1 and 2 connections, and with `-race` checks there are no leaks and all connections are returned.
- The `mdb` package's own `integration_test.go` is MySQL-specific and checks more than the shared suite: MySQL error numbers and server-side connection counts.
- A new driver provides an `mdbtest.Backend` (driver name, DSN, database-creation function, SQL to query the current database and connection ID) in its own `integration_test.go` and calls `mdbtest.Run`.
