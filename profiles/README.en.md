# profiles: project templates

[简体中文](README.md) | English

A profile is the template `drugox new` uses to create a project. It determines which services and example modules the project starts with, and which module `drugox module new` copies later. The default is `lite` if you omit `--profile`.

## Choose a profile

All five profiles provide HTTP, configuration, logging, and localization. Choose based on whether you need persistent business data, a message queue, or tenant isolation. A queue alone does not require MySQL or Redis.

| Profile | When to use it | Storage and queues | Template for new modules |
| --- | --- | --- | --- |
| [`lite`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/lite/README.en.md) | An HTTP service with no backing store | No database, Redis, or message queue required | `hello` |
| [`queue`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/queue/README.en.md) | Background work on a single host, such as processing an incoming webhook asynchronously | A queue stored in a SQLite file; requires cgo and a C compiler, but no MySQL or Redis | `hello` |
| [`standard`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/standard/README.en.md) | A CRUD service with caching | One MySQL application database and Redis; **no message queue** | `article` |
| [`plus`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/plus/README.en.md) | Persistent business data and background consumers | Adds two queues to `standard`: `webhook` uses Kafka and `mail` uses MySQL | `article` |
| [`saas`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/saas/README.en.md) | A separate application database for each tenant | Splits `plus` storage into a platform database and tenant databases; caches are tenant-scoped and queued messages carry the tenant ID | `article` |

The consumers in `queue`, `plus`, and `saas` are separate example modules, not templates for new modules. Generating a module does not add another consumer. In `saas`, business requests identify the tenant with `x-tenant-id`; project CLI commands use `--tenant`.

## Generate and run a project

The current `0.2.x` branch does not yet contain the template sources or the root `go.mod`. The links in the table point to the template guides on `dev-1.0.0`. Run this example from the root of a complete checkout of that branch. `--replace` makes the new project use the local drugox checkout:

```bash
go run ./cmd/drugox new ../myshop --profile standard --mod-path example.com/myshop --replace "$PWD"
```

Start the generated `standard` project (requires Docker Compose v2):

```bash
cd ../myshop
cp .env.example .env
docker compose up
```

For `lite`, run `make run` after copying `.env.example` to `.env`. For `queue`, run `make migrate` before `make run`, then run `make consumer` in another terminal; the HTTP service does not consume messages. Like `standard`, `plus` and `saas` start with Compose, which also starts their consumers.

## Add a module to an existing project

After installing the [drugox CLI](../cmd/drugox/README.en.md), run this from the generated project root:

```bash
drugox module new order_item
```

`drugox new` records the selected profile in `.drugox.yaml` at the project root. `module new` looks up that profile's `module_template` in `profile.yaml` and copies the template to `internal/module/order_item/`. Any migrations belonging to the template are copied to `migrations/<group>/` and numbered after the last migration in that group. The generator does not edit `cmd/app/main.go`; follow the command output to register the module.

## How profiles are discovered

In the complete source tree, each profile lives in `profiles/<name>/`, where `name` in `profile.yaml` matches the directory name. `profiles.List()` lists the embedded profiles by name; `profiles.Get(name)` returns the profile metadata and a read-only filesystem rooted at its directory. When a project is generated, `go.mod.tmpl` is rendered into the project's `go.mod`; `profile.yaml` is not copied into the project.
