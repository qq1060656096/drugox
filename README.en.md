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

The flags of `drugox new` decide what the project runs on. They are recorded in the project's `.drugox.yaml`, and `module new` checks against them which features it can add.

| Flag | Values | Default |
| --- | --- | --- |
| `--db` | `sqlite`: a local file; `mysql`, `postgres`, `sqlserver`, `oracle` | `sqlite` |
| `--cache` | `none`: no caching; `memory`: in-process; `redis`: shared by all instances | `none` |
| `--queue` | `none`; `database`: messages stored in the database; `kafka` | `none` |
| `--tenant-dbs` | add tenant databases, one per tenant, for modules with a database per tenant (`module new --with-tenant-dbs`) | no tenant databases |

Every project has a shared business database; the tables of modules without tenants and with tenants in one database (`module new --with-tenant-rows`) live there. Without `--example` the project has no business modules, and no example routes, data, migrations or queue resources. With MySQL, PostgreSQL, SQL Server, Oracle, Redis or Kafka it gets a `docker-compose.yml`, and `make up` starts them. On PostgreSQL and Oracle the tenant databases are schemas in one database; Oracle, like SQLite, needs cgo, and it also needs Oracle Instant Client at run time.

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

The [drugox CLI](cmd/drugox/README.md) generates code; `cmd/app` in the generated project runs the service, jobs, migrations, and consumers.
Run these commands **in the root of the generated project**:

```bash
go tool drugox module new product
make init
go run ./cmd/app product create --name Desk
```

`module new` generates `internal/module/product/` (HTTP create, read, update, delete and pagination, command line, validation, translated messages and tests), adds a migration that creates its table to `migrations/business/`, and registers it in `Modules` in `cmd/app/main.go`. To change the table later, create a migration with `go tool drugox migrate new product <name>`.

The generated module does not check for duplicate names: running the same `create` twice gives two records with different IDs. To make a field unique, add a unique index in a migration and check in `biz` before saving, as the book ISBN does in the `lite` example.

### Add features: --with-*

Flags add features on top of create, read, update and delete, and can be combined:

| Flag | Name | Core capabilities |
| --- | --- | --- |
| `--with-queue` | Message queue | Producer, consumer, retries, dead letters |
| `--with-job` | Background job | Job registration, running, batch processing |
| `--with-tenant-rows` | Tenants in a shared database | Data isolated by `tenant_id` |
| `--with-tenant-dbs` | A database per tenant | Each tenant has its own database |

```bash
go tool drugox module new order --with-queue --with-job --with-tenant-rows
# or make module name=order with="queue job tenant-rows"
```

- `--with-queue`: after a record is created, an event is sent to topic `order.created`; consumer group `order.audit` handles it, retrying on failure and moving it to the dead letter topic `order.audit.dlq` when the attempts run out. The topics, the producer and the consumer group are added to the queue connection `main` in `config/config.yaml`, keeping the existing settings and comments. The project needs a queue (`--queue database` or `kafka`).
- `--with-job`: registers the job `order:purge_inactive`, which deletes the records inactive for more than 30 days in batches of 500 and removes them from the cache. Run it once with `go run ./cmd/app job run order:purge_inactive`; schedule it with crontab or a Kubernetes CronJob.
- `--with-tenant-rows`: the table is in the shared business database with an extra `tenant_id` column, and every generated read and write is filtered by the current tenant; queries you add must also start from `rows()` in the `data` package, because `bizdb` adds no conditions for you.
- `--with-tenant-dbs`: each tenant has its own database; the table is created in every tenant database and the migration goes to `migrations/tenant/`. The project must be generated with `drugox new --tenant-dbs`.

Only one of the two tenant flags can be used. Modules with tenants take the tenant from the `x-tenant-id` header or `--tenant-id` on the command line, and refuse requests without one (HTTP 400); modules without tenants ignore it, and one project can mix both.

```bash
make init                                              # create the orders table, the topics and the consumer group
go run ./cmd/app order create --tenant-id a --name Desk   # saves it, then sends a created event
go run ./cmd/app queue consumer lag                    # LAG of order.audit is 1: not consumed yet
make consumer                                          # in another terminal; the log has msg="order created" ... id=1
```

Write what to do with an event in `HandleOrderCreated` in `service/event.go`. The event is sent only after the record is saved: if sending fails, the record is saved but the request reports an error. To keep both, use an outbox, as example `plus` does.

## Documentation

Apart from this README, the documentation is in Chinese. The [documentation index](docs/README.md) lists all the documentation by task: getting started, developing modules, multi-tenancy, message queues and jobs, deployment and operations, the command line, and the reference of each component. Guides that span packages:

- [Add modules to different projects](docs/guides/modules-in-projects.md): projects on each database and with tenant databases, the two kinds of multi-tenancy, and how to name, register and configure modules
- [Add a message queue to an existing module](docs/guides/add-queue.md): do it yourself, which also shows what `--with-queue` does
- [Let an AI coding assistant add features to an existing module](docs/guides/ai-assistant.md)
- [Call the book module from a new module](docs/guides/call-another-module.md): calls across modules and their order

## License

[Apache License 2.0](LICENSE)
