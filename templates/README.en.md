# templates

[简体中文](README.md) | English

`templates` embeds the project skeleton, the two module samples and the five book examples used by `drugox new` and `drugox module new`. Change them here to change what gets generated.

## Book examples

The five examples share one project skeleton. [The command line](../cmd/drugox/internal/cli/example.go) decides from the `--example` name which modules to copy, in what order to register them and which capabilities to fill in; the generator then reads the guides under `guides/` by the same name. Without `--example`, the example modules and their migrations and queue resources are not copied. The modules in the table are in registration order and link to each module's entry file.

| Example name | Learning topic | Business scenario | Business modules | Core capabilities |
| --- | --- | --- | --- | --- |
| [`lite`](guides/lite.en.md) | Basics | Book management | [Book management (`book`)](project/internal/module/book/module.go) | HTTP, CLI, CRUD, input validation |
| [`queue`](guides/queue.en.md) | Asynchronous tasks | Book management, batch import | [Book management (`book`)](project/internal/module/book/module.go)<br>[Batch import (`bookimport`)](project/internal/module/bookimport/module.go) | Asynchronous consumers, idempotency, retries, dead letters |
| [`standard`](guides/standard.en.md) | Transactions and concurrency | Book management, lending | [Book management (`book`)](project/internal/module/book/module.go)<br>[Lending (`lending`)](project/internal/module/lending/module.go) | Database transactions, concurrency control, cache consistency |
| [`plus`](guides/plus.en.md) | Reliable events | Book management, lending, availability notices | [Book management (`book`)](project/internal/module/book/module.go)<br>[Lending (`lending`)](project/internal/module/lending/module.go)<br>[Availability notices (`notice`)](project/internal/module/notice/module.go) | Transactional outbox, event-driven processing, failure compensation |
| [`saas`](guides/saas.en.md) | Multi-tenancy | Running several libraries | [Book management (`book`)](project/internal/module/book/module.go)<br>[Lending (`lending`)](project/internal/module/lending/module.go)<br>[Availability notices (`notice`)](project/internal/module/notice/module.go) | A database per tenant, tenant resolution, resource isolation |

To add or rename an example, change `example.go` together with `guides/<name>.md` and `guides/<name>.en.md`.

## Layout

| Path | Contents |
| --- | --- |
| `project/` | The single project skeleton, with import path prefix `github.com/qq1060656096/drugox/templates/project`. Its Go files are real code that builds and is tested in this repository |
| `project/internal/infra/bizdb/` | How modules reach the business database: the `default` connection of the `business` group with one database, the current tenant's database with a database per tenant |
| `project/internal/module/product/` | The sample of `crud`, the default template of `drugox module new`; `product` is renamed to the new module's name |
| `project/internal/module/ticket/` | The sample of the `queue` template: `product` plus a created event and a consumer, with the topics, producer and consumer group to add to the project's config in `_templates/`. The files the two share must be the same apart from the name; when you change `product`, change `ticket` too, as `TestQueueTemplateMatchesCRUD` checks |
| `project/internal/module/book/` and others | The modules of the book examples: `book`, `bookimport`, `lending`, `notice`, copied only with `--example` |
| `project/migrations/business/` | The table migrations of the template and the examples, one for SQLite and one for MySQL, renumbered in the order the modules are registered |
| `guides/` | The instructions of each example (Chinese and English), rendered into the project README |

## Generation rules

- Files ending in `.tmpl` are rendered with `text/template` and lose the `.tmpl`; a file that renders to only whitespace is not generated.
- When the `//go:build` line of a Go file uses only `drugox_tenant` (a database per tenant) and `drugox_mysql` (MySQL), the generator evaluates it for the project's capabilities: false skips the file, true copies it without that line.
- `_templates/` in a module directory is not copied. It holds the pieces merged into the project's `config/config.yaml`: the module's config section and its queue topics, producers and consumer groups. `drugox new --example` renders them into a new project's config, and `module new --template queue` inserts them into an existing project's config.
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
