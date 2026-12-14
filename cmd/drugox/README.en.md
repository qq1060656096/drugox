# drugox CLI

[简体中文](README.md) | English

`drugox` generates Go projects from embedded templates. It can also add a module or create SQL migration files in an existing project. It does not start the service or apply migrations; those are commands of the generated project's `cmd/app`.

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

List the names and descriptions of the profiles embedded in your CLI version. You can also run `drugox profile` without `list` for the same result:

```bash
drugox profile list
```

From the directory where you want to create your project, select a profile with `--profile`:

```bash
drugox new myshop --profile standard --mod-path example.com/myshop
```

This creates the project in `myshop/`. The target must be absent or empty. `--mod-path` sets the new project's Go module path. By default, the project depends on the drugox version that Go resolved when you installed the CLI; no `--replace` is needed. Use `--drugox-version` to specify a different dependency version.

The default profile is `lite`, which includes the SQLite-backed `article` module. For an HTTP example without a database, use `--profile hello`. Run `drugox new --help` for creation options. For local document retrieval and answers with citations, see the [rag profile](../../profiles/rag/README.en.md). Generation runs `go mod tidy` by default; pass `--no-tidy` to run it yourself later.

If you are testing changes to the **drugox source**, run this alternative from the drugox checkout root. The generated project's `go.mod` will reference that local directory instead of downloading the public version:

```bash
go run ./cmd/drugox new ../myshop --profile standard --mod-path example.com/myshop --replace "$PWD"
```

## Add a module and a migration

Run the following commands from the **generated project root**, the directory containing the project's `go.mod`:

```bash
drugox module new order_item
```

`module new` reads the profile name from `.drugox.yaml` and writes to `internal/module/order_item/` by default. For older projects without `.drugox.yaml`, pass the original profile with `--profile`. The generator does not modify `cmd/app/main.go`; follow its output to register the new module.

The old database-free `lite` profile is now called `hello`. For projects generated with that old profile, change `profile: lite` to `profile: hello` in `.drugox.yaml` before running `drugox module new`. The new [`lite`](../../profiles/lite/README.en.md) uses the SQLite-backed `internal/module/article` template; keep `profile: lite` in projects generated with it.

The new [`queue`](../../profiles/queue/README.en.md) profile ships only the `book` import example. Keep `profile: queue`: `module new` uses the `article` template from `lite` for plain SQLite CRUD without copying the consumer. If an older project has only `database.queue`, add the `database.default` application database to `config/config.yaml` before using the CRUD template. Keep the queue database. To keep generating modules without database access instead, set `profile: hello` in `.drugox.yaml`; this does not remove the existing queue.

```bash
drugox migrate new order_item add_status
```

This creates an empty SQL file in `migrations/default/` without connecting to a database. By default the filename ends in `.order_item._.sql` and applies to all drivers. Use `--group` to select a different database group. To write separate SQL for each driver, repeat `--driver`, for example `--driver mysql --driver postgres`. After filling in the SQL, run `go run ./cmd/app migrate up` in a project configured with a database and migrations.

## CLI language

The CLI supports `en` and `zh-CN`. `drugox lang` shows the active language and its source; `drugox lang set zh-CN` saves a default, and `drugox lang unset` clears it. To switch for one command, run `drugox --lang en new --help`.

Precedence, highest first: `--lang` → `DRUGOX_LANG` → saved default → system language → English.

The built-in commands of an application generated with drugox (`go run ./cmd/app --help`) pick the language of their help and notes by the last four; an application has no `--lang` flag. See [app](../../app/README.en.md#command-line-language).
