# profiles: project templates

[简体中文](README.md) | English

A profile is the template `drugox new` uses to create a project. It determines which services and example modules the project starts with, and which module `drugox module new` copies later. The default is `lite` if you omit `--profile`.

## Choose a profile

All seven profiles provide HTTP, configuration, logging, and localization. Choose based on whether you need persistent business data, a message queue, or tenant isolation. A queue alone does not require MySQL or Redis.

| Profile | When to use it | Storage and queues | Template for new modules |
| --- | --- | --- | --- |
| [`hello`](hello/README.en.md) | An HTTP service with no backing store | No database, Redis, or message queue required | `hello` |
| [`lite`](lite/README.en.md) | Single-host article CRUD | A SQLite file, no cache or queue; building requires cgo and a C compiler | `article` |
| [`queue`](queue/README.en.md) | Batch book imports, ISBN deduplication, and dead letters on one host | `book` uses separate SQLite files for application data and the queue; building requires cgo and a C compiler | `article` from `lite` |
| [`standard`](standard/README.en.md) | A CRUD service with caching | One MySQL application database and Redis; **no message queue** | `article` |
| [`plus`](plus/README.en.md) | Persistent business data and background consumers | Adds two queues to `standard`: `webhook` uses Kafka and `mail` uses MySQL | `article` |
| [`saas`](saas/README.en.md) | A separate application database for each tenant | Splits `plus` storage into a platform database and tenant databases; caches are tenant-scoped and queued messages carry the tenant ID | `article` |
| [`rag`](rag/README.en.md) | Search local documents and answer with citations | PostgreSQL + pgvector, local Ollama; no queue or Redis | `hello` |

`queue` ships with a single `book` module that demonstrates the entire flow from submission to storage. Generating a module in `queue`, `plus`, or `saas` does not add a consumer. In `saas`, business requests identify the tenant with `x-tenant-id`; project CLI commands use `--tenant`.

## Generate and run a project

Install the [drugox CLI](../cmd/drugox/README.en.md), then run this where you want to create your project:

```bash
drugox new myshop --profile standard --mod-path example.com/myshop
```

Start the generated `standard` project (requires Docker Compose v2):

```bash
cd myshop
cp .env.example .env
docker compose up
```

For `hello`, run `make run` after copying `.env.example` to `.env`. For `lite`, run `make migrate` to create the article table before `make run`. For `queue`, run `make migrate` before `make run`, then run `make consumer` in another terminal; the HTTP service does not consume messages. Like `standard`, `plus` and `saas` start with Compose, which also starts their consumers.

## Add a module to an existing project

After installing the [drugox CLI](../cmd/drugox/README.en.md), run this from the generated project root:

```bash
drugox module new order_item
```

`drugox new` records the selected profile in `.drugox.yaml` at the project root. `module new` looks up that profile's `module_template` in `profile.yaml` and copies the template to `internal/module/order_item/`. Any migrations belonging to the template are copied to `migrations/<group>/` and numbered after the last migration in that group. The generator does not edit `cmd/app/main.go`; follow the command output to register the module.

`module_template` accepts a path in the current profile or a reference to another profile in the form `<profile>:<path>`. For example, `queue` uses `lite:internal/module/article`. New projects do not include an `article` directory. Adding a module copies the plain SQLite CRUD code and table migration from the embedded `lite` profile. The project keeps `profile: queue`.

## How profiles are discovered

In the complete source tree, each profile lives in `profiles/<name>/`, where `name` in `profile.yaml` matches the directory name. `profiles.List()` lists the embedded profiles by name; `profiles.Get(name)` returns the profile metadata and a read-only filesystem rooted at its directory. When a project is generated, `go.mod.tmpl` is rendered into the project's `go.mod`; `profile.yaml` is not copied into the project.
