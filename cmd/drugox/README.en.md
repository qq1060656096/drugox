# drugox CLI

[简体中文](README.md) | English

`drugox` generates Go projects from an embedded skeleton with the capabilities you choose. It can also add a module or create SQL migration files in an existing project. It does not start the service or apply migrations; those are commands of the generated project's `cmd/app`.

## Install

With Go 1.27 or later, install the latest CLI from the public module. You do not need GitHub credentials or a `GOPRIVATE` entry for drugox.

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

`@latest` prefers the latest release, or the latest pre-release if there are no releases. If there are no suitable version tags, Go uses a pseudo-version for the latest commit on the default branch. To install the `0.3.x` branch instead, replace `@latest` with `@0.3.x`.

Make sure `GOBIN` (usually `$(go env GOPATH)/bin` if unset) is on your `PATH`, then check the installed version:

```bash
drugox version
```

## Create a project

From the directory where you want to create your project, run:

```bash
drugox new myshop --mod-path example.com/myshop
```

This creates the project in `myshop/`. The target must be absent or empty. `--mod-path` sets the new project's Go module path. By default, the project depends on the drugox version that Go resolved when you installed the CLI, and its `go.mod` pins this command with a `tool` directive, so `go tool drugox` in the project runs the same version. Use `--drugox-version` to depend on a different version. Generation runs `go mod tidy` by default; pass `--no-tidy` to run it yourself later.

Choose what the project runs on with these flags. The choice is recorded in the project's `.drugox.yaml`:

| Flag | Values | Default |
| --- | --- | --- |
| `--db` | `sqlite`, `mysql` | `sqlite` |
| `--cache` | `none`, `memory`, `redis` | `none` |
| `--queue` | `none`, `database`, `kafka` | `none` |
| `--tenant` | a business database per tenant | one database |

The default combination needs no external services; the SQLite driver uses cgo, so building needs a C compiler. Without `--example` the project has no business modules.

`--example` includes a book example. Capabilities the example needs are filled in, and flags that conflict with it are rejected (for example `--example queue --queue none`). List the examples:

```bash
drugox example
```

```bash
drugox new library --example plus --mod-path example.com/library
```

Capability flags you leave out are filled in as below; the ones you give take precedence:

| Example name | Business scenario | Business modules | Capabilities filled in |
| --- | --- | --- | --- |
| `lite` | Book management | Book management (`book`) | none |
| `queue` | Book management, batch import | Book management (`book`)<br>Batch import (`bookimport`) | `--queue database` |
| `standard` | Book management, lending | Book management (`book`)<br>Lending (`lending`) | `--cache memory` |
| `plus` | Book management, lending, availability notices | Book management (`book`)<br>Lending (`lending`)<br>Availability notices (`notice`) | `--cache memory --queue database` |
| `saas` | Running several libraries | Book management (`book`)<br>Lending (`lending`)<br>Availability notices (`notice`) | `--tenant --cache memory --queue database`; `--tenant` cannot be turned off |

The steps of the example are in the generated project's `README.en.md`. The `example` field of `.drugox.yaml` only records which example was used; `module new` later generates modules from `db`, `tenant` and `queue` alone.

If you are testing changes to the **drugox source**, run this alternative from the drugox checkout root. The generated project's `go.mod` will reference that local directory instead of downloading the public version:

```bash
go run ./cmd/drugox new ../myshop --mod-path example.com/myshop --replace "$PWD"
```

## Add a module and a migration

Run the following commands from the **generated project root**, the directory containing the project's `go.mod`:

```bash
go tool drugox module new order_item
go tool drugox module new order --template queue   # sends an event after each create; needs a queue
```

`module new` generates `internal/module/<name>/` from a template, chosen with `--template`:

| Template | Sample | What it generates | The project needs |
| --- | --- | --- | --- |
| `crud` (default) | `product` | A table: HTTP create, read, update, delete and pagination, command line, validation, translations and tests | The business database, `cache.bins.default` |
| `queue` | `ticket` | All of `crud`, plus an event sent to topic `<name>.created` after each create and consumer group `<name>.audit` that handles it, with failures going to the dead letter topic `<name>.audit.dlq` | Both of the above, plus a message queue (`--queue database` or `kafka`) |

It adds a migration that creates its table after the existing ones in `migrations/business/` (SQLite or MySQL, following `db` in `.drugox.yaml`), and registers the module in `Modules` in `cmd/app/main.go` (`--no-register` skips that). Everything it needs comes from the project: the module path in `go.mod`, `.drugox.yaml`, and `database.business` and `cache.bins.default` in `config/config.yaml` (plus the `tenant` section with a database per tenant). If something is missing, the error says how to add it.

The `queue` template adds the topics, the producer and the consumer group to the queue connection `main` in `config/config.yaml`: after the existing items of a list, or as new keys at the end of the connection, keeping the existing content and comments. A name that already exists is an error; if the file is written in a way it cannot add to (such as a list written as `[...]`), it still generates the module and prints what to add by hand. Apart from that it does not change the configuration, and it never changes other modules or existing migrations, or adds jobs. Names may only use lowercase letters, digits and underscores, and must not clash with an existing module or with the application's built-in commands or config sections. Files are written to `.drugox/tmp/` first and moved into place at the end. If a run is interrupted, the next run first removes the module directory, migrations and changes to `main.go` and `config/config.yaml` it left behind, then generates again.

When you run `drugox` rather than `go tool drugox`, its version must match the drugox version the project depends on; otherwise it fails and suggests `go tool drugox`.

```bash
go tool drugox migrate new order_item add_status
```

This creates an empty SQL file in `migrations/business/` without connecting to a database. By default the filename ends in `.order_item._.sql` and applies to all drivers. Use `--group` to select a different database group. To write separate SQL for each driver, repeat `--driver`, for example `--driver mysql --driver sqlite`. After filling in the SQL, run `make init` (or `go run ./cmd/app migrate up`).

## CLI language

The CLI supports `en` and `zh-CN`. `drugox lang` shows the active language and its source; `drugox lang set zh-CN` saves a default, and `drugox lang unset` clears it. To switch for one command, run `drugox --lang en new --help`.

Precedence, highest first: `--lang` → `DRUGOX_LANG` → saved default → system language → English.

The built-in commands of an application generated with drugox (`go run ./cmd/app --help`) pick the language of their help and notes by the last four; an application has no `--lang` flag. See [app](../../app/README.en.md#command-line-language).
