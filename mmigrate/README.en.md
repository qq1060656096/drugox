# mmigrate

[简体中文](README.md) | English

The `mmigrate` package runs plain SQL migrations per group. It corresponds to Drupal's `hook_update_N` (not Drupal's Migrate module): a project keeps its migrations in one migrations directory with one numbered sequence per group, and they run forward only, by number, with no rollback.

```go
import "github.com/qq1060656096/drugox/mmigrate"
```

The target databases come from [mdb](../mdb/README.en.md): migrations run once on each target of a group (`mdb.Manager.Targets`), so a connection with registered databases runs them once per database. Migrations run directly on mdb's connections, with no separate connection and no other migration tool. All five mdb databases are supported:

| Database | Driver name in file names | A file that fails halfway |
| --- | --- | --- |
| MySQL | `mysql` | Earlier statements have taken effect |
| PostgreSQL | `postgres` | The whole file rolls back |
| SQL Server | `sqlserver` | The whole file rolls back |
| SQLite | `sqlite` | The whole file rolls back |
| Oracle | `oracle` | Earlier statements have taken effect |

In a drugox application you do not call this package directly: the project provides its migrations directory in the `Migrations` field of `app.Options`, and the application's `migrate up` and `migrate status` commands run them; see [app](../app/README.en.md#database-migrations). `drugox migrate new` creates new migration files. The rest of this page describes the package itself.

## Features

- **One numbered sequence per group**: migration files live in the project's `migrations/<group>/`; the migrations of all modules line up in one sequence in the order they were written, so changes across modules run in order. File names carry the module name as a label.
- **Plain SQL, one file per database**: write a `.<driver>.sql` for each database you support, and a generic `._.sql` when the SQL is the same on every database.
- **Forward only**: there is no rollback; to undo a change, add a new migration, as in Drupal.
- **Check first, then run**: every operation checks all selected migrations first (file names, numbers, driver names, directives); if anything is wrong, no database is touched.
- **One codebase for single-database and multi-tenant setups**: migrations run on every target of a group; groups missing from the configuration are skipped with a warning.
- **Stops on the first error, with full details**: the error names the database, target, number, file and statement; after you fix it and run again, it continues from the migration that failed.

## Quick start

The project's migrations directory:

```text
migrations/
├── embed.go
├── default/
│   ├── 000001_20261210_create_users.user._.sql
│   ├── 000002_20261211_create_order_settings.order.mysql.sql
│   ├── 000002_20261211_create_order_settings.order.postgres.sql
│   └── 000003_20261212_add_order_settings_note.order._.sql
└── business/
    └── 000001_20261210_create_orders.order._.sql
```

Each subdirectory name is a group name in the mdb configuration: single-database projects use the `default` group by convention, and multi-tenant group names are up to you (such as `business`). Files in the root of the migrations directory are not migrations and are ignored, so `embed.go` can live there and embed the migrations into the program:

```go
// Package migrations holds the project's database migrations.
package migrations

import "embed"

// FS holds the embedded migration files; each subdirectory of its root is a group.
//
//go:embed */*.sql
var FS embed.FS
```

Run the migrations:

```go
import _ "github.com/qq1060656096/drugox/mdb/mysql" // the mdb driver; migrations need no other driver

db, err := mdb.New(cfg) // cfg is the database section; see mdb
if err != nil {
	return err
}
defer db.Close()

m := mmigrate.New(db, migrations.FS, mmigrate.WithLogger(logger.Channel("migrate")))
if err := m.Up(ctx, mmigrate.Filter{}); err != nil { // every group, every target
	return err
}
```

## Migration files

### File names

Migration file names have the form `<number>_<date>_<name>.<module>.<driver>.sql`:

| Part | Format | Notes |
| --- | --- | --- |
| Number | 6 digits | Each group counts from `000001` without gaps; decides the order |
| Date | `YYYYMMDD` | The UTC date the file was created; only tells you when it was written and does not affect the order |
| Name | Lowercase letters, digits, underscores | Says what the migration does |
| Module | Starts with a lowercase letter; lowercase letters, digits, underscores; at most 64 characters | Which module the migration belongs to; see below |
| Driver | `mysql`, `postgres`, `sqlserver`, `oracle`, `sqlite` or `_` | Which database the file is for; `_` means every database |

A group directory may contain only migration files: no other files and no subdirectories. `ParseFile` splits a file name into its parts, and `File.String` joins them back.

The module is only a label: it goes into the history table and the logs so people can tell which module a migration belongs to. It does not affect the order, and the module does not have to be registered. When a module is deleted or renamed, its applied migrations stay and must still be readable. For a migration that changes the tables of several modules, write the module mainly responsible for it.

`Create` takes the largest number in the group directory plus one and the date of `now` and creates empty files, creating the directory if needed. Without driver names it creates one generic `._.sql`; with driver names it creates one file per database, all with the same number. The driver names may include `_` to also create a generic file for the other databases:

```go
paths, err := mmigrate.Create("migrations/default", "order", "create_order_settings", time.Now(), "mysql", "postgres")
// .../000002_20261211_create_order_settings.order.mysql.sql
// .../000002_20261211_create_order_settings.order.postgres.sql

paths, err = mmigrate.Create("migrations/default", "order", "add_order_settings_note", time.Now())
// .../000003_20261211_add_order_settings_note.order._.sql
```

### One file per database

Auto-increment primary keys and column types are written differently on each database, so write one file per database for them:

```sql
-- 000001_20261210_create_users.user.mysql.sql
CREATE TABLE users (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY, name VARCHAR(64) NOT NULL);

-- 000001_20261210_create_users.user.postgres.sql
CREATE TABLE users (id BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, name VARCHAR(64) NOT NULL);
```

For statements written the same way everywhere, such as adding a column or an index, write one generic file:

```sql
-- 000002_20261211_add_users_email.user._.sql
ALTER TABLE users ADD email VARCHAR(255);
CREATE INDEX idx_users_email ON users (email);
```

On each database:

1. A `.<driver>.sql` is used if there is one;
2. Otherwise the generic `._.sql` is used;
3. If neither exists, the migration does not support that database: the operation returns `ErrUnsupportedDriver` and touches no database.

The files of one number must share the date, name and module; only the driver differs.

The driver name is gorm's `Dialector.Name()`, which is the same as the `driver` in the mdb configuration. Files are picked by SQL dialect rather than by mdb driver name, so a driver registered later that uses the MySQL dialect (such as TiDB) uses the `.mysql.sql` files.

### Several statements in one file

A migration file is split into single statements line by line and the statements run one by one, so the MySQL DSN does not need `multiStatements`. The rules are the same as [goose](https://github.com/pressly/goose)'s:

- A statement ends on the line that ends with a semicolon, once a trailing `--` comment is removed. A statement may span several lines, but **write only one statement per line**.
- Semicolons inside strings are not recognized: `'a;b'` in the middle of a line is fine, but a semicolon that happens to end a line ends the statement.
- The trailing semicolon of each statement is removed (Oracle rejects it); blank lines and `--` comment lines outside statements are skipped; the last statement may omit its semicolon.

```sql
-- 000002_20261211_add_users_email.user._.sql
ALTER TABLE users ADD email VARCHAR(255); -- a trailing comment is fine
CREATE INDEX idx_users_email
  ON users (email);
```

Stored procedures, triggers and functions contain semicolons themselves. Mark the whole block with directives, and it runs unchanged as one statement:

```sql
-- +mmigrate StatementBegin
CREATE TRIGGER orders_note BEFORE INSERT ON orders
FOR EACH ROW
BEGIN
  SET NEW.note = '';
END;
-- +mmigrate StatementEnd
```

PostgreSQL `$$ … $$` functions and Oracle PL/SQL blocks must be marked the same way. The MySQL client's `DELIMITER` and SQL Server's `GO` are not SQL and are not supported; use `StatementBegin`/`StatementEnd` instead.

A line `-- +mmigrate NoTransaction` keeps the file out of a transaction, for statements that cannot run in one, such as PostgreSQL's `CREATE INDEX CONCURRENTLY`.

### Checks

Every operation (including `Status`) checks all selected migrations before connecting to any database. If anything is wrong it returns an error and **touches no database**:

| Problem | Error | Message |
| --- | --- | --- |
| Bad file name, including a missing date, an impossible date (such as `20261399`), a missing module or driver part (the old `.sql` and `.up.sql`), or any other file | `ErrInvalidMigration` | `unexpected file <file>, want <6-digit number>_<YYYYMMDD>_<name>.<module>.<driver or _>.sql` |
| Two files share a number but differ in name, date or module | `ErrInvalidMigration` | `duplicate version 000002: 000002_20261211_a.user._.sql and 000002_20261212_b.order._.sql` |
| A gap in the numbers, or numbering does not start at 000001 | `ErrInvalidMigration` | `missing version 000002 before 000003_20261210_c.user._.sql` |
| Unknown driver name, such as `.postgresql.sql` or `.down.sql` | `ErrInvalidMigration` | `unknown driver "postgresql" in …` |
| Misused directives (nested, Begin without End, inside a statement, unknown) | `ErrInvalidMigration` | `<file>: line 3: …` |
| For some target's database, a number has neither `.<driver>.sql` nor `._.sql` | `ErrUnsupportedDriver` | `version 000001 has neither .postgres.sql nor ._.sql (target …)` |

Messages name the group, as in `mmigrate: invalid migration: group default: …`. Known driver names are the five built-in ones, `_`, and the dialects of the configured connections. File names are checked when the migrations directory is read, in every group; driver names and driver support are checked only in the groups selected by the `Filter`.

`Check(fsys, dialects...)` runs the checks above except driver support without a database, in every group. Put it in a unit test to catch problems before committing; pass the names of custom dialects used in the configuration in `dialects`:

```go
func TestMigrations(t *testing.T) {
	require.NoError(t, mmigrate.Check(migrations.FS))
}
```

The order of dates is not checked. **When two branches each add a migration with the same number**, the merge fails with `duplicate version`: renumber the file merged later to the next number, and leave its date alone. Do not run migrations that are not merged yet on shared databases (test or staging environments): the history table goes by number only, so after a renumbering another migration would be taken as applied and skipped.

## Forward only

As in Drupal, there is no rollback: do not change, delete or renumber migrations that have already run (especially in production); to undo a change, add a new migration. Deleting an old file leaves a gap in the numbers and the operation fails; changing the content or name of an applied migration goes unnoticed, and it does not run again.

## History table

Each target database has one history table, `mmigrate_history`. A row is inserted after each migration finishes; rows are only inserted, never updated:

| Column | Notes |
| --- | --- |
| `version` | Migration number; the primary key |
| `module` | The module part of the file name; for people to read |
| `name` | The `<date>_<name>` part of the file name, such as `20261210_create_users`; for people to read |
| `applied_at` | When the migration finished (UTC) |

- gorm creates the table for the database's dialect on the first `Up`. `Status` only reads: without the table it reports every migration as pending and creates nothing.
- How far a database has got is just the largest number recorded; migrations with larger numbers are pending.
- If the largest recorded number is beyond the files, the database is newer than the code (for example, an old instance still running during a rolling deploy): `Up` skips the database with a warning instead of failing, and `Status` reports a `Version` larger than `Latest`.

## How a run works

On each target database:

1. **Pin a connection**: for a target with a database name, mdb's `Use` switches to that database; otherwise a connection is borrowed from the connection's pool. All migrations for the database run on this connection.
2. **Prepare**: create the history table if needed.
3. **Run**: read the number the database has reached, then run each migration with a larger number, inserting a history row when each one finishes.

**There is no lock: run migrations from one place only.** Several processes running `Up` on the same database conflict: the later ones usually fail when creating a table or adding a column, and on MySQL and Oracle the `INSERT`s and `UPDATE`s in a migration may run twice. Run migrations once per deploy (for example, as a step in the deploy pipeline, or a Kubernetes Job with a single instance), not when each replica of the application starts.

When a migration fails:

- **PostgreSQL, SQLite, SQL Server**: DDL can run in a transaction, so each migration file and its history row run in one transaction and roll back together. Fix the file and run `Up` again.
- **MySQL, Oracle**: DDL commits implicitly, so statements run one by one. Statements before the failure have taken effect, and no history row is inserted. Fix the database by hand based on the error, fix the file, and run `Up` again; it continues from the migration that failed.

Notes:

- Migrations run on the application's connections, so timeouts in the DSN (such as MySQL's `readTimeout`) also apply to migrations; leave enough time for slow DDL such as adding a column to a large table.
- The databases (schemas on PostgreSQL and Oracle) must already exist; this package does not create them.
- On Oracle, gorm-oracle's `HasTable` only looks at the login user's tables, so this package queries `ALL_TABLES` for the current schema instead.

## Order and filters

Groups are sorted by name → each group's targets (sorted by connection name, then database name) → on each target, the group's migrations by number. The first error stops the run, and no later migrations or targets are processed. Errors look like this:

```text
mmigrate: up mysql business.cluster_1.tenant_2 version 000002 (000002_20261211_add_note.order._.sql): statement 2: Error 1064 (42000): …
```

Each finished migration logs one info record (`msg="mmigrate applied"`, with group, connection, database, number, module, file and duration).

`Filter` narrows the scope by group, connection or database; an empty field means no filtering on it. A group has a single sequence, so you cannot run just one module's migrations:

```go
err := m.Up(ctx, mmigrate.Filter{})                                       // everything
err = m.Up(ctx, mmigrate.Filter{Group: "business", Database: "tenant_2"}) // one tenant database

statuses, err := m.Status(ctx, mmigrate.Filter{Group: "business"})
for _, s := range statuses {
	fmt.Println(s.Target.Database, s.Driver, s.Version, s.Latest, s.Pending)
}
```

When a new tenant is set up, register its database with mdb's `AddDatabase` in the same process, then run with a database filter:

```go
if err := db.AddDatabase("business", "cluster_1", "tenant_6"); err != nil {
	return err
}
err := m.Up(ctx, mmigrate.Filter{Group: "business", Database: "tenant_6"})
```

`ctx` is checked between migrations; a running statement is canceled through `ctx` by the database driver.

## Groups missing from the configuration

If the migrations directory has a `business/` directory but the configuration has no `business` group, the directory is skipped with a warning (`mmigrate skipped: group not configured`). This is not an error, and the migrations do not run in another group (such as `default`) instead.

## Mapping to Drupal

| Drupal | mmigrate |
| --- | --- |
| `hook_update_N()` (in each module's `.install`) | The project's `migrations/<group>/<number>_<date>_<name>.<module>.<driver>.sql`; the module in the file name is only a label |
| Numbering of `N` (each module counts on its own) | Migration numbers (one sequence per group, shared by all modules, starting at 000001) |
| `hook_update_dependencies()` (order across modules) | Not needed: a group has a single sequence and runs in number order |
| `system.schema` in `key_value` (the N each module has reached) | The history table `mmigrate_history` in each database, recording the number the database has reached |
| `update.php`, `drush updb` | `Migrator.Up` |
| `drush updatedb-status` | `Migrator.Status` |
| After a failed update, fix it and run again; it continues from the failed one | Same |
| No rollback; undoing a change means writing a new update | Same: no rollback; add a new migration to undo a change |

Drupal's Migrate module (ETL described in YAML that imports data from other systems) is not what this package corresponds to.

## Errors

| Error | Meaning |
| --- | --- |
| `ErrInvalidName` | An invalid migration name, module name or driver name for `Create` |
| `ErrInvalidMigration` | Invalid files in the migrations directory; see [Checks](#checks) |
| `ErrUnsupportedDriver` | A migration does not support some target's database |

Check them with `errors.Is`. When a migration fails, the database driver's error is returned, wrapped with the database, target, number, file and statement.

## API overview

| Name | Description |
| --- | --- |
| `File`, `ParseFile(name) (File, bool)` | The parts of a migration file name; `File.String` joins them back |
| `Check(fsys, dialects...) error` | Checks a migrations directory without a database; see [Checks](#checks) |
| `Generic` | The `_` driver part, meaning every database |
| `Create(dir, module, name, now, drivers...) ([]string, error)` | Creates empty migration files with the next number in a group directory, one per database when driver names are given |
| `New(db, fsys, opts...) *Migrator` | Creates a `Migrator`; `fsys` is the migrations directory, one subdirectory per group |
| `WithLogger(l)` | Option for `New` that sets the logger; defaults to `slog.Default()` |
| `Filter` | Selects targets by group, connection and database; empty fields do not filter |
| `(*Migrator).Up(ctx, f) error` | Runs every pending migration |
| `(*Migrator).Status(ctx, f) ([]Status, error)` | For each target: the number reached, the largest number, and the pending numbers |
| `Status` | One item returned by `Status` |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mmigrate
```

## Testing

```bash
go test ./mmigrate/...
```

- Unit tests cover file name and number checks, `Check`, line-based statement splitting, `Create`, filters and `NoTransaction`. `ExampleParseFile` and `ExampleCreate` in `example_test.go` have `// Output:` and run as tests; `ExampleMigrator` needs MySQL, so it is compiled but not run.
- `suite_test.go` is one set of cases run on real databases: single database, multi-tenant databases, `Status` and newly added migrations, a database newer than the code, invalid files running nothing, groups missing from the configuration, a `StatementBegin`/`StatementEnd` block on each database (trigger, function, PL/SQL), and fixing and rerunning after a failure. The migrations directories are in `testdata`: one create-table file per database, and generic files for adding columns and indexes.
- The SQLite suite runs as a unit test, with a temporary database file per case (cgo required). SQLite cannot switch databases, so the multi-database case is skipped.

The MySQL, PostgreSQL, SQL Server and Oracle suites are integration tests. They use the same environment variables as [mdb](../mdb/README.en.md#testing) and are skipped when those are not set:

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/?parseTime=true' \
DRUGOX_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable' \
DRUGOX_TEST_SQLSERVER_DSN='sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable' \
go test -race -tags integration ./mmigrate/...
```

- The DSNs have no database name. Each case creates its own database (a schema on PostgreSQL and Oracle), named like `drugox_mmigrate_1a2b3c4d`, and drops it when the test ends.
- Verified on MySQL 9.7, PostgreSQL 18 and SQL Server 2022. The Oracle suite needs Oracle Instant Client and `DRUGOX_TEST_ORACLE_DSN`, and has not yet been run against a real Oracle database.
