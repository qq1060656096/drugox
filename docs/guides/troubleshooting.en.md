# Troubleshooting

[简体中文](troubleshooting.md) | English

Problems are grouped by when you meet them; each gives what you see or the error, then the cause and what to do. Commands run in the root of the generated project, and the app's commands are written `go run ./cmd/app ...`. Command-line messages follow the language setting; the English originals are shown here.

## Installing and generating

### The drugox command is not found after installing

`go install` puts commands in `$(go env GOPATH)/bin` (or `GOBIN` when set), and that directory has to be in `PATH`. Inside a project you do not need the global command: use `go tool drugox`.

### `target directory is not empty`

`drugox new` generates only into a missing or empty directory and never overwrites files. Choose another directory, or empty it first.

### `this project depends on drugox ..., but this command is drugox ...`

The globally installed `drugox` differs from the version the project depends on. In the project, use `go tool drugox module new ...`, whose version `go.mod` pins, see [Upgrading drugox](upgrade.en.md).

## Building

### `cgo: C compiler "..." not found`

The SQLite and Oracle drivers use cgo, so building needs a C compiler: `xcode-select --install` on macOS, `apt install build-essential` on Debian and Ubuntu. The generated `Makefile` turns cgo on explicitly, so a missing compiler fails the build right away.

### `Binary was compiled with 'CGO_ENABLED=0', go-sqlite3 requires cgo to work`

A SQLite project was built with cgo off: without a C compiler `go build` turns cgo off on its own and still succeeds, and the error only comes when the database is opened. Install a C compiler and build with `make build`, or `CGO_ENABLED=1 go build ...`.

### `DPI-1047: Cannot locate a 64-bit Oracle Client library`

The Oracle driver needs the Oracle Instant Client at run time. Install it on the machine that runs the app; on macOS, point to it with `libDir="..."` in the DSN. The generated `Dockerfile` uses an image that includes the Instant Client, see [mdb: oracle](../../mdb/README.en.md#oracle).

### `GLIBC_x.xx not found` in the image

A binary built with cgo links glibc dynamically, so the build and runtime base images must match. The generated `Dockerfile` already pairs them; if you change one base image, change the other with it.

## Startup and configuration

Run `go run ./cmd/app config check` first: it connects to nothing and reports every config problem at once.

### `mconfig: missing environment variables: ...`

The config refers to `${VAR}`, but the variable is not set and has no default. Set the environment variable, put it in `.env` in the project root (for development), or write `${VAR:-default}` in the config, see [mconfig: Environment variables](../../mconfig/README.en.md#environment-variables).

### `app: unknown config section "..."`

Top-level sections can only be the components' sections and the names of registered modules. Either the section name is misspelled, or the module was removed from `cmd/app/main.go` and its config section was left behind.

### `make up` reports `docker: unknown command: docker compose`

Docker has no compose plugin. Docker Desktop includes it; on Linux install the `docker-compose-plugin` package. With only the standalone `docker-compose` (v2 or later, since `make up` uses `--wait`), run `make up COMPOSE=docker-compose` and `make down COMPOSE=docker-compose`, or `export COMPOSE=docker-compose` first.

### `app: ping database: ...`

The database cannot be reached at startup. For projects on MySQL and the other databases, start the services with `make up` (docker compose) first, then check the DSN that `config check` prints (with the password masked). When Redis cannot be reached the error is `app: ping redis: ...`.

### `app: listen ...: address already in use`

The port is taken. Change `HTTP_ADDR` in `.env`, or `http.addr` in the config.

### The shipped binary says `unknown command "migrate"`

The project was generated with `drugox new --commands`, and the shipped binary has only the listed built-in commands. Run migrations and the like with the binary built by `make build-ops`; in development, `make init` and the other targets already build with `-tags drugox_app_all_commands`, see [Attaching only the built-in commands you need](../../app/README.en.md#attaching-only-the-built-in-commands-you-need).

## Databases and migrations

### A migration fails halfway

`migrate up` stops at the first error. On PostgreSQL, SQLite and SQL Server the failed migration is rolled back as a whole, so fix the migration file and run again; on MySQL and Oracle DDL commits on its own and the statements before the failure have taken effect, so fix the database by hand first, then fix the migration file and run again, see [mmigrate: How a run works](../../mmigrate/README.en.md#how-a-run-works). Never edit a migration that has been applied; change tables with a new migration from `go tool drugox migrate new`.

### Several instances migrate at startup and some fail

`migrate up` takes no lock. Run it once on its own in the deployment, never in every replica's start command, see [Deployment and operations](deploy.en.md#deployment-order).

## Multi-tenancy

### `Missing tenant`, `Invalid tenant ID`, `Unknown tenant` (HTTP 400)

All three mean a module with tenants cannot use the current tenant; modules without tenants ignore the tenant. The messages are in `lang.default_language`, which is `zh-CN` in a generated project, where they read "缺少租户", "租户 ID 不合法" and "租户不存在":

- `Missing tenant` (`Missing tenant; pass it with --tenant-id` on the command line): no tenant was given. Send the `x-tenant-id` header with HTTP requests, add `--tenant-id <tenant>` on the command line.
- `Invalid tenant ID`: the tenant ID breaks the rules. The framework accepts only 1 to 64 letters, digits or `_` `.` `@` `+` `-`, starting with a letter or digit; a generated project also requires lowercase letters, digits and `_` only in `TenantID` of `internal/infra/bizdb` (so that it makes a database name `tenant_<id>`), and the project can change that rule.
- `Unknown tenant`: with a database per tenant, the tenant has no database in the config, see [Deployment and operations: A new tenant's database](deploy.en.md#a-new-tenants-database).

## Message queues

### Messages are sent but nobody handles them, and `queue consumer lag` keeps growing

Consumers do not run inside `serve`, and `make run` does not consume. Run `make consumer` (that is, `queue consumer run --all`) in another terminal; in deployment, run consumer processes of their own.

### `mqueue: topic not found in the backend: topic ... on connection ..., create it with queue topic create`

Before running, consumers check that the topics they subscribe to and their dead letter topics exist. Run `queue topic create --all` (part of `make init`), then `queue consumer create --all`.

### `table mqueue_partitions does not exist, run migrate up first`

With the database as the queue backend, the queue tables are created by a migration. Run `migrate up` first (part of `make init`).

### Where do messages that fail go

When the handler returns an error the message is retried in place, handled `attempts` times in all; after that the consumer group's `on_exhausted` decides: `dead_letter` moves it to the dead letters, which you handle with `queue dead-letter list`, `show`, `replay` and `skip`; `drop` logs it and drops it. See [mqueue: Failure handling](../../mqueue/README.en.md#failure-handling).
