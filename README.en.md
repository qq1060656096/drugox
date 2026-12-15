# drugox 0.3.x

[简体中文](README.md) | English

drugox is a framework and scaffolding tool for modular Go backend services. When you generate a project, you choose the business database, cache, message queue, and whether each tenant gets its own database. The default combination needs no external services. You write the business logic in modules and register them explicitly in the application entry point. The framework loads configuration, starts the modules, and releases resources on shutdown.

## Quick start: run a book example

Use Go 1.27 or later ([go.mod](go.mod) specifies toolchain `go1.27.5`) and a C compiler (the SQLite driver uses cgo). Install the latest CLI directly from the public Go module. No checkout or GitHub credentials are needed:

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

Make sure Go's binary install directory is on your `PATH`, then run this in the directory where you want the project:

```bash
drugox new library --example lite --mod-path example.com/library
```

The scaffolder creates `library/`, writes its own drugox version to the new project's `go.mod` (and pins it as `go tool drugox`), and runs `go mod tidy`. The target directory must not exist or must be empty.

```bash
cd library
make init                       # apply migrations; safe to repeat, keeps the data
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

In another terminal:

```bash
curl -s -H 'Accept-Language: en' localhost:8080/books/1
```

It returns book 1 as JSON with the hyphens removed from the ISBN: `"isbn":"9780132350884"`. Register the same book again and the command reports that the ISBN is already registered. The project's `README.en.md` walks through the whole example. The project's default language is zh-CN, so command line messages are in Chinese unless you change `lang.default_language` in `config/config.yaml`.

## Choose the capabilities

The flags of `drugox new` decide what the project runs on. They are recorded in the project's `.drugox.yaml`, and `module new` generates modules to match.

| Flag | Values | Default |
| --- | --- | --- |
| `--db` | `sqlite`: a local file; `mysql` | `sqlite` |
| `--cache` | `none`: no caching; `memory`: in-process; `redis`: shared by all instances | `none` |
| `--queue` | `none`; `database`: messages stored in the database; `kafka` | `none` |
| `--tenant` | a business database per tenant, chosen by the `x-tenant-id` header over HTTP and `--tenant` on the command line | one database |

Without `--example` the project has no business modules, and no example routes, data, migrations or queue resources. With MySQL, Redis or Kafka it gets a `docker-compose.yml`, and `make up` starts them.

## Book examples

`--example` adds a set of book management modules. Each example covers one topic, from the basics to multi-tenancy in the order of the table below. Each example runs from an empty directory: missing capabilities are filled in, and flags that conflict with the example are rejected. Run `drugox example` to list them.

| Example name | Learning topic | Business scenario | Business modules | Core capabilities |
| --- | --- | --- | --- | --- |
| `lite` | Basics | Book management | Book management (`book`) | HTTP, CLI, CRUD, input validation |
| `queue` | Asynchronous tasks | Book management, batch import | Book management (`book`)<br>Batch import (`bookimport`) | Asynchronous consumers, idempotency, retries, dead letters |
| `standard` | Transactions and concurrency | Book management, lending | Book management (`book`)<br>Lending (`lending`) | Database transactions, concurrency control, cache consistency |
| `plus` | Reliable events | Book management, lending, availability notices | Book management (`book`)<br>Lending (`lending`)<br>Availability notices (`notice`) | Transactional outbox, event-driven processing, failure compensation |
| `saas` | Multi-tenancy | Running several libraries | Book management (`book`)<br>Lending (`lending`)<br>Availability notices (`notice`) | A database per tenant, tenant resolution, resource isolation |

Examples with a queue run the HTTP service and the consumers as two processes: `make run` does not consume messages, so run `make consumer` in another terminal. An example name only names a topic, not a project tier: for your own project, choose the capabilities with the flags above.

## Develop business modules

The [drugox CLI](cmd/drugox/README.en.md) generates code; `cmd/app` in the generated project runs the service, jobs, migrations, and consumers.
Run these commands **in the root of the generated project**:

```bash
go tool drugox module new product
make init
go run ./cmd/app product create --name Desk
```

`module new` generates `internal/module/product/` (HTTP create, read, update, delete and pagination, command line, validation, translated messages and tests), adds a migration that creates its table to `migrations/business/`, and registers it in `Modules` in `cmd/app/main.go`. Following `.drugox.yaml`, it uses the project's business database and cache, and the current tenant's database in a project with a database per tenant. It does not change other modules, the configuration or existing migrations, and adds no topics, consumer groups or jobs. To change the table later, create a migration with `go tool drugox migrate new product <name>`.

## Component guides

| Task | Where to start |
| --- | --- |
| Register modules, control startup and shutdown order, run one-off jobs | [app](app/README.en.md), [mjob](mjob/README.en.md) |
| Write HTTP endpoints, validate input, translate responses | [mhttpx](mhttpx/README.en.md), [mvalid](mvalid/README.en.md), [mlang](mlang/README.en.md) |
| Load configuration and environment variables, log by channel | [mconfig](mconfig/README.en.md), [mlog](mlog/README.en.md) |
| Manage database connections and apply SQL migrations by database group | [mdb](mdb/README.en.md), [mmigrate](mmigrate/README.en.md) |
| Connect to Redis and use in-process or Redis-backed caching | [mredis](mredis/README.en.md), [mcache](mcache/README.en.md) |
| Publish messages, run consumers, handle retries and dead letters | [mqueue](mqueue/README.en.md) |
| Resolve tenant IDs from requests and select a tenant database | [mtenant](mtenant/), the `saas` example |
| Change the scaffold's project skeleton, module template and examples | [templates](templates/README.en.md) |

## License

[Apache License 2.0](LICENSE)
