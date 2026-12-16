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

The [drugox CLI](cmd/drugox/README.en.md) generates code; `cmd/app` in the generated project runs the service, jobs, migrations, and consumers.
Run these commands **in the root of the generated project**:

```bash
go tool drugox module new product
make init
go run ./cmd/app product create --name Desk
```

`module new` generates `internal/module/product/` (HTTP create, read, update, delete and pagination, command line, validation, translated messages and tests), adds a migration that creates its table to `migrations/business/`, and registers it in `Modules` in `cmd/app/main.go`. To change the table later, create a migration with `go tool drugox migrate new product <name>`.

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
# or make module name=order with="queue job tenant"
```

- `--with-queue`: after a record is created, an event is sent to topic `order.created`; consumer group `order.audit` handles it, retrying on failure and moving it to the dead letter topic `order.audit.dlq` when the attempts run out. The topics, the producer and the consumer group are added to the queue connection `main` in `config/config.yaml`, keeping the existing settings and comments. The project needs a queue (`--queue database` or `kafka`).
- `--with-job`: registers the job `order:purge_inactive`, which deletes the records inactive for more than 30 days in batches of 500 and removes them from the cache. Run it once with `go run ./cmd/app job run order:purge_inactive`; schedule it with crontab or a Kubernetes CronJob.
- `--with-tenant-rows`: the table is in the shared business database with an extra `tenant_id` column, and every read and write is filtered by the current tenant.
- `--with-tenant-dbs`: each tenant has its own database; the table is created in every tenant database and the migration goes to `migrations/tenant/`. The project must be generated with `drugox new --tenant-dbs`.

Only one of the two tenant flags can be used. Modules with tenants take the tenant from the `x-tenant-id` header or `--tenant` on the command line, and refuse requests without one (HTTP 400); modules without tenants ignore it, and one project can mix both.

```bash
make init                                              # create the orders table, the topics and the consumer group
go run ./cmd/app order create --tenant a --name Desk   # saves it, then sends a created event
go run ./cmd/app queue consumer lag                    # LAG of order.audit is 1: not consumed yet
make consumer                                          # in another terminal; the log has msg="order created" ... id=1
```

Write what to do with an event in `HandleOrderCreated` in `service/event.go`. The event is sent only after the record is saved: if sending fails, the record is saved but the request reports an error. To keep both, use an outbox, as example `plus` does.

## Development examples

Each of the three examples below starts from a newly generated project, and the commands run in the project root. Where code changes, only what to add is shown; the rest stays as generated.

### Add modules to different projects

`module new` is the same command in every project; how the migration is written depends on the project's `.drugox.yaml`:

| Project | Generate it with | Migration of the new module | When trying it |
| --- | --- | --- | --- |
| SQLite (default) | `drugox new shop -m example.com/shop` | `migrations/business/000001_<date>_create_products.product.sqlite.sql` | Just `make init` |
| MySQL | `drugox new shop -m example.com/shop --db mysql --cache redis` | `migrations/business/000001_<date>_create_products.product.mysql.sql` | `cp .env.example .env` and `make up` first, then `make init` |
| PostgreSQL, SQL Server, Oracle | `drugox new shop -m example.com/shop --db postgres` (or `sqlserver`, `oracle`) | `migrations/business/000001_<date>_create_products.product.postgres.sql` (or `.sqlserver.sql`, `.oracle.sql`) | As for MySQL; install Oracle Instant Client first for Oracle |
| With tenant databases | `drugox new saas -m example.com/saas --tenant-dbs` | Modules with `--with-tenant-dbs` in `migrations/tenant/`, and `make init` creates the table in every tenant's database; other modules in `migrations/business/` | For modules with tenants, add `--tenant <tenant>` on the command line and the `x-tenant-id` header over HTTP |
| Book example | `drugox new library -m example.com/library --example lite` | `migrations/business/000002_<date>_create_authors.author.sqlite.sql`, numbered after the `book` migration | As for SQLite |

Both kinds of multi-tenancy keep each tenant's data to itself:

```bash
# Tenants in a shared database: works in any project
go tool drugox module new product --with-tenant-rows
make init                                               # the products table gets a tenant_id column
go run ./cmd/app product create --tenant a --name Desk
go run ./cmd/app product list --tenant b                # "total": 0: tenant b does not see tenant a's data
go run ./cmd/app product list                           # Error: Invalid or missing tenant; pass it with --tenant

# A database per tenant: the project needs tenant databases
drugox new saas -m example.com/saas --tenant-dbs
cd saas
go tool drugox module new product --with-tenant-dbs
make init                                               # creates the products table in both tenant_a and tenant_b
go run ./cmd/app product create --tenant a --name Desk
curl -s -H 'x-tenant-id: a' localhost:8080/products/1   # while make run is running
```

Module names, registration and configuration:

```bash
go tool drugox module new order_item                            # words joined by underscores: the table and route are order_items
go tool drugox module new person --plural people                # an irregular plural: the table and route are people
go tool drugox module new audit --no-register                   # leaves main.go alone and prints the import and audit.Module() to add
go tool drugox module new order --with-queue --no-save-config   # leaves config/config.yaml alone and prints the queue settings to add
go tool drugox module new order --with-queue --dry-run          # changes nothing and prints the files and changes it would make
```

### Add a message queue to an existing module

For a new module, use `--with-queue`, see “Develop business modules” above. Below is how to add one yourself to a module you already generated, which also shows what `--with-queue` does; to have an AI coding assistant do it, see the next section.

The example: after a product is created, send a message to topic `product.created`; consumer group `product.audit` receives it and logs a line. Add them in the steps below.

Generate the project with a queue, then the module:

```bash
drugox new shop -m example.com/shop --queue database   # or --queue kafka
cd shop
go tool drugox module new product
```

**1. Declare the topic, producer and consumer group** in the `queue` section of `config/config.yaml`, under connection `main`, at the same level as `connection:`:

```yaml
    topics:
      - name: product.created
        partitions: 1
        retention: 168h
    producers:
      - name: product                # the code gets the producer by this name
        delivery_timeout: 5s
    consumers:
      - group_id: product.audit      # every consumer group needs a module that registers its handler in code
        topics: [product.created]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 3                  # a handler that returns an error runs 3 times in all
        backoff: 1s
        on_exhausted: drop           # drop the message when the attempts run out; to keep it for replay use dead_letter, see example queue
```

With Kafka, a producer also needs `acks`, `enable_idempotence` and `compression_type`; copy them from the configuration that `--example queue --queue kafka` generates.

**2. Leave a hook in the service for after a create.** In `internal/module/product/service/product.go`:

```go
type ProductService struct {
	uc *biz.ProductUsecase
	// Created 不为 nil 时在新建成功后调用；它返回错误时 CreateProduct 也返回错误，但记录已经保存了
	Created func(ctx context.Context, p Product) error
}

// CreateProduct now ends with:
	reply := &CreateProductReply{Product: toProduct(p)}
	if s.Created != nil {
		if err := s.Created(ctx, reply.Product); err != nil {
			return nil, err
		}
	}
	return reply, nil
```

**3. Send and consume in the module.** In `internal/module/product/module.go`, importing `encoding/json`, `strconv` and `github.com/qq1060656096/drugox/mqueue`:

```go
		Boot: func(_ context.Context, a *app.App) error {
			// ...the generated code; after svc is created, add:
			producer, err := a.Queue.MustConnection("main").Producer("product")
			if err != nil {
				return err
			}
			svc.Created = func(ctx context.Context, p service.Product) error {
				value, err := json.Marshal(p)
				if err != nil {
					return err
				}
				_, err = producer.Send(ctx, "product.created", mqueue.Message{Key: strconv.FormatUint(p.ID, 10), Value: value})
				return err
			}
			return nil
		},
		// add Consumers to app.Module:
		Consumers: func(a *app.App) {
			log := a.Log.Channel("product")
			a.Queue.MustConnection("main").MustConsumer("product.audit", func(ctx context.Context, msg mqueue.TopicMessage) error {
				log.InfoContext(ctx, "product created", "key", msg.Key, "value", string(msg.Value))
				return nil
			})
		},
```

**4. Run it.**

```bash
make init                                     # creates the products table, topic product.created and consumer group product.audit
go run ./cmd/app product create --name Desk   # saves the product, then sends a message
go run ./cmd/app queue consumer lag           # LAG of product.audit is 1: not consumed yet
make consumer                                 # in another terminal; the log has a line msg="product created" ... key=1
```

The message is sent only after the record is saved: if sending fails, the record is saved but the request reports an error. To lose neither the write nor the message, use an outbox, as example `plus` does.

### Let an AI coding assistant add features to an existing module

`module new` only generates new modules and never changes existing ones. To add an HTTP API, commands, a background job or messages to an existing module, or another resource (the CRUD of a new table) to it, hand the work to an AI coding assistant (Claude Code, Codex and so on). A generated project has guides for it (in Chinese):

| File | Contents |
| --- | --- |
| `docs/agent/module-reference.md` | Common steps: check the target module's tenancy, generate a temporary reference module with `go tool drugox module new <entity>_ref --no-register`, rename and move code after it, delete the reference, `make check` |
| `docs/agent/module-http.md`, `module-cmd.md`, `module-job.md`, `module-queue.md`, `module-crud.md` | One per feature: the flags for the reference, what to move, and what to write for the business |

`AGENTS.md` lists these guides (and `CLAUDE.md` includes it), so just say what you want, for example:

```text
Add a background job to the order module that closes orders unpaid for more than 30 minutes
Add order items (order_item) to the order module, with product_id, quantity and price
```

The reference is generated by the drugox version the project depends on, so the code follows the same layers and names as `module new` output, with the project's database and tenancy.

### Call the book module from a new module

The example: add a review module `review` to a project of book example `lite`. A review can refer to a book (`book_id`), and that book must exist.

```bash
drugox new library -m example.com/library --example lite
cd library
go tool drugox module new review   # registered after book.Module()
```

**1. Add the field `book_id`.** `make init` has not run yet, so edit the generated migration directly:

- `migrations/business/000002_<date>_create_reviews.review.sqlite.sql`: after the `description` line add `book_id INTEGER NOT NULL DEFAULT 0,`; 0 means no book.
- `Review` in `biz`, `record` in `data` and `Review` in `service`: add `BookID uint64` after `Description`, tagged `json:"book_id"` in `record` and `service.Review`. Keep the field order of `biz.Review` and `service.Review` the same: `toReview` converts between them directly. Add a `BookID` line to `toBiz` and `toRecord` in `data`.
- Add `` BookID uint64 `json:"book_id"` `` to `CreateReviewRequest` and `UpdateReviewRequest` in `service`; `CreateReview` and `UpdateReview` pass `BookID: in.BookID` when they build `biz.Review`.
- Add `"book_id": p.BookID,` to the map that `Update` in `data` writes.
- Add a flag to `create` in `entry/cmd.go`: `f.Uint64Var(&req.BookID, "book-id", 0, "ID of the book reviewed")`.

**2. Check the book in the service.** A service calls only usecases, across modules too: use book's `BookUsecase`. In `internal/module/review/service/review.go`, where `bookbiz` is `example.com/library/internal/module/book/biz`:

```go
type ReviewService struct {
	uc *biz.ReviewUsecase
	// Books 是 book 模块的业务规则，在模块的 Boot 里设置，用来检查图书存在
	Books *bookbiz.BookUsecase
}

// checkBook 在 id 不为 0 时检查图书存在，不存在时返回 book 模块的 biz.ErrNotFound。
func (s *ReviewService) checkBook(ctx context.Context, id uint64) error {
	if id == 0 || s.Books == nil {
		return nil
	}
	_, err := s.Books.GetBook(ctx, id)
	return err
}
```

`CreateReview` and `UpdateReview` call it after validation and before saving:

```go
	if err := s.checkBook(ctx, in.BookID); err != nil {
		return nil, err
	}
```

**3. Declare the dependency and get book's usecase in the module.** In `internal/module/review/module.go`, importing `example.com/library/internal/module/book`:

```go
		Requires: []string{"book"}, // book 要在 main.go 里注册在 review 前面
		Boot: func(_ context.Context, a *app.App) error {
			// ...the generated code; after svc is created, add:
			books, err := book.NewUsecase(a) // book 模块导出的构造函数，用同一个业务库和缓存
			if err != nil {
				return err
			}
			svc.Books = books
			return nil
		},
```

**4. Turn "book not found" into a message.** Add a case to `httpError` in `entry/http.go` and to `cmdError` in `entry/cmd.go`, with `bookbiz` as above:

```go
	case errors.Is(err, bookbiz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Book not found")) // in cmd.go: errors.New(mlang.T(ctx, "Book not found"))
```

The book module already translates "Book not found".

**5. Run it.**

```bash
make init
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"   # book 1
go run ./cmd/app review create --name "Worth reading" --book-id 1        # "book_id": 1
go run ./cmd/app review create --name "Lost" --book-id 99                # Error: Book not found
curl -s localhost:8080/reviews --json '{"name":"Lost","book_id":99}'    # 404, "detail":"Book not found" (while make run is running)
go test ./internal/module/review/...
```

From another module, use only what it exports for others: here `book.NewUsecase`, book's `biz.BookUsecase` and `biz.ErrNotFound`. To change another module's data in the same transaction, such as taking a copy when a book is borrowed, see how `lending` uses book's `stock` package in example `standard`.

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
