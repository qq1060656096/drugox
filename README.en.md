# drugox 0.3.x

[简体中文](README.md) | English

drugox is a framework and scaffolding tool for modular Go backend services. Start with `hello` for an HTTP service that needs no database, or choose a profile with caching, message queues, or a separate database per tenant. You write the business logic in modules and register them explicitly in the application entry point. The framework loads configuration, starts the modules, and releases resources on shutdown.

## Quick start: run an HTTP service

Use Go 1.27 or later ([go.mod](go.mod) specifies toolchain `go1.27.5`). Install the latest CLI directly from the public Go module. No checkout or GitHub credentials are needed:

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

Make sure Go's binary installation directory is on your `PATH`, then run this from the directory where you want to create your project:

```bash
drugox new myshop --profile hello --mod-path example.com/myshop
```

The CLI creates `myshop/`, records its own drugox version in the new project's `go.mod`, and runs `go mod tidy`. The target directory must be empty or not yet exist.

```bash
cd myshop
cp .env.example .env
go run ./cmd/app serve
```

In another terminal, call the endpoint provided by the `hello` module:

```bash
curl -sS -H 'Accept-Language: en' 'http://localhost:8080/hello?name=Gopher'
```

Expect `{"message":"Hi, Gopher!"}`. Change the language in the request header to `zh-CN` and the same endpoint returns `{"message":"你好，Gopher！"}`.

## Choose a project profile

All seven profiles include HTTP, configuration, logging, and translation support. Run `drugox profile list` (or simply `drugox profile`) to see the profiles embedded in your CLI and their descriptions. Select one with `--profile` when creating a project. The default is `lite`.

| Profile | Choose it when | What you get |
| --- | --- | --- |
| [hello](profiles/hello/README.en.md) | You only need HTTP endpoints | A `hello` example with no external services |
| [lite](profiles/lite/README.en.md) | You need persistent CRUD on one machine without a cache | The `article` HTTP API and CLI read and write a SQLite file directly; building requires cgo and a C compiler |
| [queue](profiles/queue/README.en.md) | You want to import books in batches on one machine | `book` demonstrates batch publishing, ISBN deduplication, retries, and dead letters. Books and messages use separate SQLite files; no external services required |
| [standard](profiles/standard/README.en.md) | You need a CRUD service with caching | An `article` example, one MySQL application database, and Redis; no message queue |
| [plus](profiles/plus/README.en.md) | You need both CRUD and background consumers | `standard` plus two queue examples: `webhook` uses Kafka and `mail` uses MySQL |
| [saas](profiles/saas/README.en.md) | Each tenant needs a separate application database | `plus` with separate platform and tenant databases, tenant-scoped caching, and tenant IDs carried in queue messages |
| [rag](profiles/rag/README.en.md) | You want to search local Markdown or plain-text files and get answers that cite the source passages | Ollama generates embeddings and answers locally; PostgreSQL with pgvector stores and retrieves passages. No Redis or message queue |

In profiles with queues, the HTTP server and the consumer run as separate processes: `serve` does not consume messages. Follow the profile links for startup instructions.

## Develop a business module

The [drugox CLI](cmd/drugox/README.en.md) generates code; the generated project's `cmd/app` runs the service, jobs, migrations, and consumers.
From the **generated project root**, run:

```bash
drugox module new order_item
```

The scaffolder creates `internal/module/order_item/` from the profile recorded in `.drugox.yaml`. It leaves the entry point unchanged. Follow the printed instructions to register the new module in `Modules` in `cmd/app/main.go`, then run `go run ./cmd/app route list` to see its routes. For projects that use a database, `drugox migrate new` only creates SQL files. Fill them in, then apply them with `go run ./cmd/app migrate up`.

## Component guides

| Task | Where to start |
| --- | --- |
| Register modules, control startup and shutdown order, run one-off jobs | [app](app/README.en.md), [mjob](mjob/README.en.md) |
| Write HTTP endpoints, validate input, translate responses | [mhttpx](mhttpx/README.en.md), [mvalid](mvalid/README.en.md), [mlang](mlang/README.en.md) |
| Load configuration and environment variables, log by channel | [mconfig](mconfig/README.en.md), [mlog](mlog/README.en.md) |
| Manage database connections and apply SQL migrations by database group | [mdb](mdb/README.en.md), [mmigrate](mmigrate/README.en.md) |
| Connect to Redis and use in-process or Redis-backed caching | [mredis](mredis/README.en.md), [mcache](mcache/README.en.md) |
| Publish messages, run consumers, handle retries and dead letters | [mqueue](mqueue/README.en.md) |
| Resolve tenant IDs from requests and select a tenant database | [mtenant](mtenant/), [saas example](profiles/saas/README.en.md) |

## License

[Apache License 2.0](LICENSE)
