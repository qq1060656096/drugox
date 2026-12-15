# templates

[简体中文](README.md) | English

`templates` embeds the project skeleton, the module template and the five book examples used by `drugox new` and `drugox module new`. Change them here to change what gets generated.

## Layout

| Path | Contents |
| --- | --- |
| `project/` | The single project skeleton, with import path prefix `github.com/qq1060656096/drugox/templates/project`. Its Go files are real code that builds and is tested in this repository |
| `project/internal/infra/bizdb/` | How modules reach the business database: the `default` connection of the `business` group with one database, the current tenant's database with a database per tenant |
| `project/internal/module/product/` | The template of `drugox module new`; `product` is renamed to the new module's name |
| `project/internal/module/book/` and others | The modules of the book examples: `book`, `bookimport`, `lending`, `notice`, copied only with `--example` |
| `project/migrations/business/` | The table migrations of the template and the examples, one for SQLite and one for MySQL, renumbered in the order the modules are registered |
| `guides/` | The instructions of each example (Chinese and English), rendered into the project README |

## Generation rules

- Files ending in `.tmpl` are rendered with `text/template` and lose the `.tmpl`; a file that renders to only whitespace is not generated.
- When the `//go:build` line of a Go file uses only `drugox_tenant` (a database per tenant) and `drugox_mysql` (MySQL), the generator evaluates it for the project's capabilities: false skips the file, true copies it without that line.
- `_templates/` in a module directory is not copied. It holds the pieces merged into the project's `config/config.yaml`: the module's config section and its queue topics, producers and consumer groups.
- The placeholders `drugox-project` and `drugox_project` are replaced with the project name and the library name.

See the package documentation for the details: `go doc ./templates`.

## Checks after a change

```bash
go test ./templates/...
go test -tags drugox_tenant ./templates/...
go test -tags drugox_mysql ./templates/...     # the MySQL data layer tests run only with BIZDB_TEST_MYSQL_DSN set
go test ./cmd/drugox/...
go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/   # generates projects, builds, tests and runs them following the examples
```
