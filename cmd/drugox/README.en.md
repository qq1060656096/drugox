# drugox CLI

[简体中文](README.md) | English

`drugox` generates Go projects from embedded templates. It can also add a module or create SQL migration files in an existing project. It does not start the service or apply migrations; those are commands of the generated project's `cmd/app`.

## Install

Use a complete source checkout, such as `dev-1.0.0`, with `go.mod` and `profiles/` at the repository root. The current `0.1.x` branch does not yet include either, so the CLI cannot be built directly from this branch.

Run the following from the root of the complete checkout, with the Go binary installation directory on your `PATH`:

```bash
go install ./cmd/drugox
```

```bash
drugox version
```

## Create a project

From the same checkout root, run:

```bash
drugox new ../myshop --profile standard --mod-path example.com/myshop --replace "$PWD"
```

This creates a project in the sibling directory `myshop`. The target must be absent or empty. `--mod-path` sets the new project's Go module path; `--replace` makes it depend on this local drugox checkout. For a development build without a release version, pass `--replace` or specify a dependency version with `--drugox-version`.

The default profile is `lite`. Run `drugox new --help` to list the available profiles and their descriptions. Generation runs `go mod tidy` by default; pass `--no-tidy` to run it yourself later.

## Add a module and a migration

Run the following commands from the **generated project root**, the directory containing the project's `go.mod`:

```bash
cd ../myshop
drugox module new order_item
```

`module new` reads the profile name from `.drugox.yaml` and writes to `internal/module/order_item/` by default. For older projects without `.drugox.yaml`, pass the original profile with `--profile`. The generator does not modify `cmd/app/main.go`; follow its output to register the new module.

```bash
drugox migrate new order_item add_status
```

This creates an empty SQL file in `migrations/default/` without connecting to a database. By default the filename ends in `.order_item._.sql` and applies to all drivers. Use `--group` to select a different database group. To write separate SQL for each driver, repeat `--driver`, for example `--driver mysql --driver postgres`. After filling in the SQL, run `go run ./cmd/app migrate up` in a project configured with a database and migrations.

## CLI language

The CLI supports `en` and `zh-CN`. `drugox lang` shows the active language and its source; `drugox lang set zh-CN` saves a default, and `drugox lang unset` clears it. To switch for one command, run `drugox --lang en new --help`.

Precedence, highest first: `--lang` → `DRUGOX_LANG` → saved default → system language → English.
