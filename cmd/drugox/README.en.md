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

### Shell completion

`drugox completion <shell>` generates the completion script for bash, zsh, fish or powershell; once it is loaded, Tab completes subcommands and flags. For zsh, add this line after `compinit` in `~/.zshrc` and open a new terminal:

```bash
source <(drugox completion zsh)
```

For bash use `source <(drugox completion bash)` (bash-completion must be installed); for fish use `drugox completion fish | source`. See `drugox completion <shell> --help` for the details of each shell.

Completion works only when you run `drugox` directly: with `go tool drugox …` in a project, the shell completes the `go` command, not drugox's subcommands.

## Create a project

From the directory where you want to create your project, run:

```bash
drugox new myshop --mod-path example.com/myshop
```

This creates the project in `myshop/`. The target must be absent or empty. `--mod-path` sets the new project's Go module path. By default, the project depends on the drugox version that Go resolved when you installed the CLI, and its `go.mod` pins this command with a `tool` directive, so `go tool drugox` in the project runs the same version. Use `--drugox-version` to depend on a different version. Generation runs `go mod tidy` by default; pass `--no-tidy` to run it yourself later.

Choose what the project runs on with these flags. The choice is recorded in the project's `.drugox.yaml`:

| Flag | Values | Default |
| --- | --- | --- |
| `--db` | `sqlite`, `mysql`, `postgres`, `sqlserver`, `oracle` | `sqlite` |
| `--cache` | `none`, `memory`, `redis` | `none` |
| `--queue` | `none`, `database`, `kafka` | `none` |
| `--tenant-dbs` | add tenant databases, one per tenant, for modules with a database per tenant | no tenant databases |

The default combination needs no external services; the SQLite driver uses cgo, so building needs a C compiler. The other databases are started with docker compose by `make up`; on PostgreSQL and Oracle the tenant databases are schemas in one database; the Oracle driver uses cgo too and needs Oracle Instant Client at run time. Every project has a shared business database (`database.business`); modules with tenants in one database (`module new --with-tenant-rows`) use it too and need no project flag. Without `--example` the project has no business modules.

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
| `saas` | Running several libraries | Book management (`book`)<br>Lending (`lending`)<br>Availability notices (`notice`) | `--tenant-dbs --cache memory --queue database`; `--tenant-dbs` cannot be turned off, and the other examples do not take it |

The steps of the example are in the generated project's `README.en.md`. The `example` field of `.drugox.yaml` only records which example was used; `module new` later checks which features it can use from `db`, `tenant_dbs` and `queue` alone.

### Only some built-in commands

The generated app has all the built-in commands by default (`serve`, `migrate`, `queue` and the others). For an app that only runs jobs and commands and should not expose anything else, list the ones to keep with `--commands`, or keep none with `--no-commands`:

```bash
drugox new report --mod-path example.com/report --commands job,version
drugox new agent --mod-path example.com/agent --no-commands
```

- `--commands` takes only real built-in command names, comma-separated: `serve`, `lang`, `config`, `module`, `route`, `job`, `migrate`, `queue`, `version`, `completion`; `help` is always there. The list goes into `BuiltinCommands` in `cmd/app/main.go` (see [app](../../app/README.en.md#attaching-only-the-built-in-commands-you-need)) and is kept there only. The two flags cannot be used together, nor with `--example`.
- The app you ship (`make build`, `make docker-build`) has only the listed built-in commands, plus all the modules' commands. `make init`, `make lang`, `make consumer` and the other development and operations targets build with `-tags drugox_app_all_commands` and have every built-in command; `make build-ops` builds such a binary, `bin/<project name>-ops`, to run migrations and the like in deployment.
- Without `serve` the project has no HTTP server: no `make run`, no `.air.toml`, no `http` config section, no default command in the Dockerfile, and `module new` generates no HTTP API.

If you are testing changes to the **drugox source**, run this alternative from the drugox checkout root. The generated project's `go.mod` will reference that local directory instead of downloading the public version:

```bash
go run ./cmd/drugox new ../myshop --mod-path example.com/myshop --replace "$PWD"
```

## Add a module and a migration

Run the following commands from the **generated project root**, the directory containing the project's `go.mod`:

```bash
go tool drugox module new order_item
go tool drugox module new order --with-queue --with-job --with-tenant-rows
```

`module new` generates `internal/module/<name>/` from the sample `product`: a table with HTTP create, read, update, delete and pagination, command line, validation, translations and tests. The layers are named as in Kratos; for `order_item`, `data` has `NewData` and the repository `orderItemRepo` (`NewOrderItemRepo`, with `Save`, `Update`, `FindByID`, `List` and `Delete`), `biz` has the `OrderItemRepo` interface and `OrderItemUsecase`, and `service` has `OrderItemService` with methods such as `CreateOrderItem(ctx, *CreateOrderItemRequest) (*CreateOrderItemReply, error)`. Flags add features on top and can be combined:

| Flag | Name | Feature | The project needs |
| --- | --- | --- | --- |
| `--with-queue` | Message queue | Each create sends an event to topic `<name>.created` (producer); consumer group `<name>.audit` handles it (consumer), retrying on failure and moving it to the dead letter topic `<name>.audit.dlq` when the attempts run out | A message queue (`--queue database` or `kafka`) |
| `--with-job` | Background job | Registers the job `<name>:purge_inactive`, run with `job run`, which deletes the records inactive for more than 30 days in batches of 500 and removes them from the cache | Nothing |
| `--with-tenant-rows` | Tenants in a shared database | The table is in the shared business database with a `tenant_id` column; every read and write is filtered by the current tenant | The `tenant` section, `cache.bins.tenant` |
| `--with-tenant-dbs` | A database per tenant | Each tenant has its own database, chosen by the current tenant; the table is created in every tenant database | `drugox new --tenant-dbs`, the `tenant` section, `cache.bins.tenant` |

Only one of the two tenant flags can be used; without either, the data is not split by tenant and the cache is `cache.bins.default`. Modules with tenants take the tenant from the `x-tenant-id` header, or `--tenant-id` on the command line; the job handles every tenant itself and takes no `--tenant-id`. Newly generated projects have all of this configuration.

It adds a migration that creates its table (the one for SQLite, MySQL, PostgreSQL, SQL Server or Oracle, following `db` in `.drugox.yaml`) after the existing ones of its group: `migrations/tenant/` with `--with-tenant-dbs`, `migrations/business/` otherwise. It registers the module in `Modules` in `cmd/app/main.go` (`--no-register` skips that). Everything it needs comes from the project: the module path in `go.mod`, `.drugox.yaml`, and the database group, the cache bin and the `tenant` section in `config/config.yaml`. If something is missing, the error says how to add it. When the project kept only some built-in commands with `drugox new --commands`, it follows `BuiltinCommands` in `cmd/app/main.go`: without `serve` it generates no HTTP interface (`entry/http.go` and the module's `Routes`), and `--with-job` and `--with-queue` need `job` and `queue` in the list.

`--with-queue` adds the topics, the producer and the consumer group to the queue connection `main` in `config/config.yaml`: after the existing items of a list, or as new keys at the end of the connection, keeping the existing content and comments. A name that already exists is an error; if the file is written in a way it cannot add to (such as a list written as `[...]`), it still generates the module and prints what to add by hand. When the configuration the app runs with is not `config/config.yaml` (such as one per environment, or a configuration service), add `--no-save-config`: it neither changes nor checks that file and prints what to add instead; `.drugox.yaml` is still checked. Apart from that it does not change the configuration, and it never changes other modules or existing migrations. Names may only use lowercase letters, digits and underscores, and must not clash with an existing module or with the application's built-in commands or config sections. Files are written to `.drugox/tmp/` first and moved into place at the end. If a run is interrupted, the next run first removes the module directory, migrations and changes to `main.go` and `config/config.yaml` it left behind, then generates again.

When you run `drugox` rather than `go tool drugox`, its version must match the drugox version the project depends on; otherwise it fails and suggests `go tool drugox`.

```bash
go tool drugox migrate new order_item add_status
```

This creates an empty SQL file without connecting to a database, in the group that already has the module's migrations (`migrations/tenant/` for a module with a database per tenant), or in `migrations/business/` if there is none. By default the filename ends in `.order_item._.sql` and applies to all drivers. Use `--group` to choose the database group. To write separate SQL for each driver, repeat `--driver`, for example `--driver mysql --driver sqlite`. After filling in the SQL, run `make init` (or `go run -tags drugox_app_all_commands ./cmd/app migrate up`: the build tag mounts `migrate` even when the shipped binary leaves it out).

## Dry runs

Commands that change something take `--dry-run`: they change nothing and print what they would do; the checks and errors are the same as in a real run, so a script can try a command first. `drugox new` lists the files it would generate; `module new` lists the files and migrations it would generate and the changes it would make to `cmd/app/main.go` and `config/config.yaml`; `migrate new` prints the file names it would create; `lang set` and `lang unset` print what they would save or remove. Read-only commands do not have this flag.

## Exit codes

There are only two: 0 on success and 1 on error, with the error message on stderr. A wrong argument, a misspelled command or shell name (with `--help` too), an existing directory, and a failed generation or check all exit with 1. In scripts, check for 0:

```bash
set -e                                          # stop at the first step that is not 0
go tool drugox module new order --dry-run      # check first; a problem stops here
go tool drugox module new order
```

Applications generated by drugox do the same; see [app: Command line](../../app/README.en.md#command-line).

## CLI language

The CLI supports `en` and `zh-CN`. `drugox lang` shows the active language and its source; `drugox lang set zh-CN` saves a default, and `drugox lang unset` clears it. To switch for one command, run `drugox --lang en new --help`.

Precedence, highest first: `--lang` → `DRUGOX_LANG` → saved default → system language → English.

The built-in commands of an application generated with drugox (`go run ./cmd/app --help`) pick the language of their help and notes by the last four; an application has no `--lang` flag. See [app](../../app/README.en.md#command-line-language).
