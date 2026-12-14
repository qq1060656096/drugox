# app

[简体中文](README.md) | English

The `app` package is drugox's application kernel. It creates components on demand from configuration (logging, translation, database, Redis, cache, message queue), wires up routes and middleware, boots and shuts down modules in order, and provides the command line (`serve`, `lang extract`, `config check`, `module list`, `route list`, `job list`, `job run`, `migrate status`, `migrate up`, `queue topic list`, `queue topic create`, `queue consumer list`, `queue consumer lag`, `queue consumer run`, `queue dead-letter list`, `queue dead-letter show`, `queue dead-letter replay`, `queue dead-letter skip`, `version`).

```go
import "github.com/qq1060656096/drugox/app"
```

A project's `main.go` only calls `Main`, passing the modules explicitly and the project's database migrations in `Migrations`:

```go
func main() {
	app.Main(app.Options{
		Modules:    []app.Module{article.Module(), user.Module()},
		Migrations: migrations.FS,
	})
}
```

These are the names business code uses most:

| Name | Purpose |
| --- | --- |
| `Main(opts)` | Runs the command line; called from `main.go` |
| `Options` | The registered modules (`Modules`), the project's migrations directory (`Migrations`), and more |
| `Module` | Declares a module: name, requirements, translations, boot, routes, shutdown, commands, jobs, consumers |
| `App` | Modules receive it in `Boot` and `Routes` and get components such as `DB`, `Cache`, `Queue`, and `Log` from it |
| `New`, `Boot`, `Handler`, `Shutdown` | Use the kernel without the command line, mainly for tests |

This package wires together mconfig, mlog, mlang, mhttpx, mtenant, mdb, mmigrate, mjob, mredis, mcache, and mqueue; see each package's documentation for how to use the components. It does not do automatic module discovery, hooks and events, enabling required modules automatically, or enabling and uninstalling modules at runtime; see [Not provided](#not-provided).

## Features

- **`main.go` only calls `Main`**: modules are listed explicitly in `Options.Modules`, and registration order is boot order. There is no directory scanning, registry, or `init()` side effect.
- **Components are created from config**: with no `database` section there is no database (`a.DB` is nil), and the same goes for Redis, cache and the queue. A service that only uses logging and translation needs no database.
- **A wrong config fails startup**: top-level section names can only be core sections or module names. Misspelled section names and each section's validation errors are all reported at once, and the app never starts quietly on defaults.
- **Fixed order**: modules `Boot` and register routes in registration order and `Shutdown` in reverse. If `Boot` fails, only the modules that already started are shut down, and components are closed in reverse order of creation.
- **One route group per module**: middleware a module `Use`s on its own group does not affect other modules. 404, 405, and tenant identification failures are all RFC 9457 problem JSON, with messages translated into the request's language.
- **Translations can be overridden layer by layer**: they load in the order mhttpx → mvalid → app → modules → the project's `translations/`, so a project can change any translation from the framework or a module.
- **A command line out of the box**: graceful shutdown, translation extraction, config checking (sensitive values redacted), module and route listing, running scheduled jobs, running database migrations, running the queue's consumers, and version printing; modules can add their own subcommands too.
- **Migrations belong to the project**: the project's migrations live in one migrations directory with one numbered sequence per group, so changes across modules run in the order they were written.

## Quick start

Directory layout. All paths are relative to the project root, and commands run from the project root:

```text
shop/
├── cmd/shop/main.go
├── config/config.yaml
├── .env                                  # optional, ignored if missing
├── translations/                         # optional, project-level translations, loaded last
└── internal/module/article/
    ├── module.go
    └── translations/zh-CN.toml
```

`config/config.yaml`:

```yaml
app:
  name: shop
  env: dev
http:
  addr: "127.0.0.1:8080"
log:
  level: info
  outputs:
    - driver: console
lang:
  default_language: en
  languages: [en, zh-CN]
cache:
  bins:
    default: {driver: memory}
article:                     # the module's own config section; the section name is the module name
  page_size: 20
```

`internal/module/article/module.go`:

```go
package article

//go:embed translations
var files embed.FS

type Config struct {
	PageSize int `mapstructure:"page_size"`
}

func Module() app.Module {
	translations, _ := fs.Sub(files, "translations")
	var cfg Config
	return app.Module{
		Name:         "article",
		Translations: translations,
		Boot: func(ctx context.Context, a *app.App) error {
			if err := a.Config.Decode("article", &cfg); err != nil {
				return err
			}
			a.Log.Channel("article").InfoContext(ctx, "article module booted", "page_size", cfg.PageSize)
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Get("/articles/{id}", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
				if chi.URLParam(r, "id") != "1" {
					return mhttpx.NotFound(mlang.T(r.Context(), "Article not found"))
				}
				return mhttpx.WriteJSON(w, http.StatusOK, map[string]any{"id": 1, "title": "Hello"})
			}))
		},
	}
}
```

`internal/module/article/translations/zh-CN.toml`:

```toml
["Article not found"]
other = "文章不存在"
```

`cmd/shop/main.go`:

```go
package main

import (
	"github.com/qq1060656096/drugox/app"

	"example.com/shop/internal/module/article"
)

func main() { app.Main(app.Options{Modules: []app.Module{article.Module()}}) }
```

Start it; press Ctrl+C to shut down gracefully:

```text
$ go run ./cmd/shop serve
time=2026-12-10T23:44:56.006+08:00 level=INFO msg="article module booted" channel=article page_size=20
time=2026-12-10T23:44:56.006+08:00 level=INFO msg="http server started" channel=http addr=127.0.0.1:8080
```

```text
$ curl localhost:8080/articles/1
{"id":1,"title":"Hello"}

$ curl -H 'Accept-Language: zh-CN' localhost:8080/articles/2
{"type":"about:blank","title":"未找到","status":404,"detail":"文章不存在","instance":"/articles/2","request_id":"AIXPG2J3SRZYCQPSGROZDKBVTY"}

$ curl localhost:8080/nope
{"type":"about:blank","title":"Not Found","status":404,"instance":"/nope","request_id":"E4W2IHUSRJJFOSKYT4QU66IAIZ"}

$ curl -i -X DELETE localhost:8080/articles/1
HTTP/1.1 405 Method Not Allowed
Allow: GET
...
{"type":"about:blank","title":"Method Not Allowed","status":405,"instance":"/articles/1","request_id":"2BL2SLTIADVKGW6TRWS4GII7UQ"}

$ curl localhost:8080/healthz
{"status":"ok","checks":{}}
```

One access log line per request:

```text
time=2026-12-10T23:44:56.023+08:00 level=INFO msg="http request" channel=http method=GET path=/articles/2 status=404 bytes=149 duration=62.917µs request_id=AIXPG2J3SRZYCQPSGROZDKBVTY
```

## Modules

A module is a self-contained piece of business functionality, declared with a `Module` struct. Everything except `Name` is optional:

| Field | Description |
| --- | --- |
| `Name` | The module name; see the rules below. It is also the suggested log channel name (`a.Log.Channel(Name)`) and module config section name (`a.Config.Decode(Name, &cfg)`) |
| `Requires []string` | Names of the modules this module depends on; see [Module requirements](#module-requirements) |
| `Translations fs.FS` | The module's translations directory, with `<language>.toml` files directly in its root; for the format see [mlang](../mlang/README.en.md#translation-files). When using embed, `fs.Sub` to the translations directory first |
| `Boot func(ctx, a) error` | Assembles services at startup: get `a.DB`, `a.Redis`, `a.Cache`, `a.Log`, and so on. Returning an error fails startup |
| `Routes func(r, a)` | Registers routes after all modules have booted. `r` is this module's own route group, and middleware `Use`d on `r` applies only to this module |
| `Shutdown func(ctx) error` | Releases the resources acquired in `Boot` at shutdown. Called in reverse registration order, and only for modules whose `Boot` succeeded |
| `Commands func(a) []*cobra.Command` | The module's own subcommands, attached to the root command; see [Module commands](#module-commands) |
| `Jobs func(a) []mjob.Job` | The module's jobs, which run to completion and are run by the system scheduler through `job run`; see [Module jobs](#module-jobs) |
| `Consumers func(a) []mqueue.Consumer` | The module's message queue consumers, run by `queue consumer run` in a long-running process; see [Module consumers](#module-consumers) |

Modules are listed explicitly in `Options.Modules` and passed to `Main`; there is no auto-discovery. If one module depends on another, list it in `Requires` and register it first. Modules do not carry database migrations; migrations belong to the project, see [Database migrations](#database-migrations).

### Module names

- Start with a lowercase letter and contain only lowercase letters, digits, and underscores, at most 64 characters;
- Must not collide with a core config section: `app`, `http`, `log`, `lang`, `tenant`, `database`, `redis`, `cache`, `queue`;
- Must be unique.

If a name is invalid, `New` returns `ErrInvalidModule`, with the errors for all modules returned at once:

```text
app: invalid module: modules[0] name "Article", must match [a-z][a-z0-9_]* and be at most 64 characters
app: invalid module: modules[1] name "cache" is a core config section
app: invalid module: duplicate module name "user"
```

The limit of 64 matches the longest module name in migration file names and the width of the `module` column in the migration history table `mmigrate_history`; see [Database migrations](#database-migrations).

### Module requirements

When a module uses another module, list the module it depends on in `Requires`:

```go
app.Module{
	Name:     "order_item",
	Requires: []string{"order"},
	// ...
}
```

`New` checks that every module in a module's `Requires` is registered and comes before it, so the required module boots first and shuts down last. Otherwise it returns `ErrUnmetRequirement`, together with any module name errors, all at once:

```text
app: unmet module requirement: module order_item requires order, which is not registered; register order before order_item
app: unmet module requirement: module order_item requires order, which is registered after it; register order before order_item
app: unmet module requirement: module order requires itself
```

- It only checks; it never adds modules or reorders them. `main.go` alone decides which modules are used and in what order they boot.
- List only the modules this module depends on directly; their own requirements are declared by those modules.
- Two modules that require each other cannot both come first, so they get `registered after it`.

### Module configuration

A module's config lives in a top-level section with the same name as the module. The module decodes and validates it itself in `Boot`; app only checks the section name:

```yaml
article:
  page_size: 20
```

```go
Boot: func(ctx context.Context, a *app.App) error {
	cfg := Config{PageSize: 10} // default values
	if err := a.Config.Decode("article", &cfg); err != nil {
		return err
	}
	return cfg.Validate() // returning an error fails startup
},
```

If the section does not exist, `Decode` leaves `cfg` unchanged, so fill in defaults before decoding. Decoding is strict: a field in the section that `Config` does not have is an error; see [mconfig](../mconfig/README.en.md#decoding).

### Route groups

Each module's `Routes` receives its own group of `a.Router`. The group already carries the common middleware (plus tenant middleware when a `tenant` section is configured):

```go
Routes: func(r chi.Router, a *app.App) {
	r.Use(mhttpx.Authenticate(auth)) // applies only to this module's routes
	r.Get("/articles/{id}", mhttpx.Handle(h.get))
	r.Route("/admin/articles", func(r chi.Router) {
		r.Use(mhttpx.RequireAuth)
		r.Post("/", mhttpx.Handle(h.create))
	})
},
```

Groups isolate middleware, not paths: if two modules register the same method and path, the later one wins. Each module chooses its own path prefix.

### Module commands

Commands returned by `Commands` are attached to the root command and can have subcommands:

```go
Commands: func(a *app.App) []*cobra.Command {
	reindex := &cobra.Command{
		Use:   "reindex",
		Short: "Rebuild the article search index",
		RunE: func(cmd *cobra.Command, args []string) error {
			db := a.DB.MustDefault() // when this runs, a has been New'd and Boot'ed
			return rebuild(cmd.Context(), db)
		},
	}
	parent := &cobra.Command{Use: "article", Short: "Article tools"}
	parent.AddCommand(reindex)
	return []*cobra.Command{parent}
},
```

```bash
go run ./cmd/shop article reindex
```

- When commands are constructed, `a` is not initialized yet; use `a` only inside the command's `Run` or `RunE`.
- Running a command first does `New` and `Boot` (calling every module's `Boot` and `Routes`, but not starting HTTP), and after the command finishes calls `Shutdown` with `http.shutdown_timeout`. If `Boot` fails, the command is not run and the error is returned.
- While the command runs, `cmd.Context()` already carries `a.Lang`, so `mlang.T(cmd.Context(), ...)` translates into `lang.default_language`.
- Subcommands are handled the same way; a parent command that only groups and has no `Run` does not initialize `a`.
- If a name collides with a built-in command (`serve`, `lang`, `config`, `module`, `route`, `job`, `migrate`, `version`) or another module's command, `Command` and `Main` panic.

### Module jobs

`Jobs` returns the module's jobs (`Job` from [mjob](../mjob/README.en.md)). A job runs to completion and does not stay resident; the system scheduler (crontab, a Kubernetes CronJob) runs it with `job run <module>:<job>`:

```go
Jobs: func(a *app.App) []mjob.Job {
	return []mjob.Job{{
		Name:        "clean_drafts", // the full job name is article:clean_drafts
		Description: "Delete drafts not updated for 30 days",
		Run: func(ctx context.Context) error {
			return cleanDrafts(ctx, a.DB.MustDefault()) // a is already New'd and Booted when the job runs
		},
	}}
},
```

```text
0 3 * * * cd /srv/shop && ./shop job run article:clean_drafts
```

- As with `Commands`, `a` is not initialized yet when the jobs are built; use `a` only inside the job's `Run`.
- A job name starts with a lowercase letter and contains only lowercase letters, digits and underscores. It does not include the module name and only has to be unique within the module; the full job name is `<module>:<job>`, used by `job list`, `job run` and the logs. `Command` and `Main` panic on an invalid name or a name repeated within a module.
- No scheduling, locking, retries or timeouts: the run time lives in the system scheduler, and a job that must not run in parallel locks in `Run` itself. See [mjob](../mjob/README.en.md#what-it-does-not-do).
- Jobs take no arguments; work that needs them is a [module command](#module-commands).

### Module consumers

`Consumers` returns the module's message queue consumers (the `Consumer` of [mqueue](../mqueue/README.en.md)). Messages are sent with `a.Queue`, and the consumers run in the long-running `queue consumer run` process:

```go
func Module() app.Module {
	var svc *service
	return app.Module{
		Name: "order",
		Boot: func(ctx context.Context, a *app.App) error {
			svc = newService(a.DB.MustDefault(), a.Queue.MustTopic("order_created")) // the topic to send to
			return nil
		},
		Consumers: func(a *app.App) []mqueue.Consumer {
			return []mqueue.Consumer{{
				Name:   "order_send_email", // unique in the whole application, without the module name
				Topics: []string{"order_created"},
				Handler: func(ctx context.Context, msg mqueue.Message) error {
					return svc.sendEmail(ctx, msg) // booted by now; a message may be handled more than once, so it must be safe to repeat
				},
			}}
		},
	}
}
```

- A consumer's settings (timeouts, retries, dead letters) go in `queue.consumers.<consumer name>` in the configuration. The consumers registered in code and those in the configuration must match one to one; one more or one fewer makes `New` fail. For the configuration see [mqueue](../mqueue/README.en.md#config).
- `New` calls `Consumers` when it creates the queue, after logging, the database and the other components are created and before `Boot`; when a `Handler` runs, `a` is booted. The `queue` section is required when any module returns consumers.
- Consumer names are unique in the whole application, and `New` fails when two modules use the same name. The name is also the consumer group ID; do not change it after going live.
- `serve` does not run consumers: the HTTP server and the consumers are deployed and scaled apart, and the consumers run with `queue consumer run`; see [queue commands](#queue-commands).

## Database migrations

Migrations belong to the project: all of the project's migrations live in one migrations directory, passed in `Options.Migrations`. Each subdirectory is a group from the `database` configuration with one numbered sequence; the migrations of all modules line up in that sequence in the order they were written, and each file name says which module it belongs to. For file names, per-database files and the rules for several statements in one file, see [mmigrate](../mmigrate/README.en.md).

```text
migrations/
├── embed.go
└── default/
    ├── 000001_20261210_create_users.user._.sql
    ├── 000002_20261211_create_articles.article._.sql
    └── 000003_20261212_add_articles_slug.article._.sql
```

`embed.go` embeds the migrations into the program, and `main.go` passes them to `Main`:

```go
// Package migrations holds the project's database migrations.
package migrations

import "embed"

// FS holds the embedded migration files; each subdirectory of its root is a group.
//
//go:embed */*.sql
var FS embed.FS
```

```go
func main() {
	app.Main(app.Options{
		Modules:    []app.Module{user.Module(), article.Module()},
		Migrations: migrations.FS,
	})
}
```

- Create new migration files with `drugox migrate new <module> <name>`: the number is the largest in the group plus one, and the date is today.
- Migrations are run by [`migrate up`](#migrate-status-and-migrate-up), not when `serve` starts.
- Within a group, migrations run by number, so changes across modules run in the order they were written: the migration that creates `users` has the smaller number and runs first.
- The module in a file name is only a label, written to the history table and the logs. It does not affect running, and the module does not have to be registered; when a module is renamed or deleted, its applied migrations stay.
- Migrations only go forward, with no rollback: do not change or delete applied migrations; to undo a change, add a new migration.

## Lifecycle

| Phase | What it does |
| --- | --- |
| `New` | Read config → check top-level section names → decode and validate all sections at once → create mlog → create mlang and load translations → create mdb, mredis, and mcache as needed → collect the modules' consumers and create mqueue if configured → wire up routes |
| `Boot` | Ping the database and Redis → call each module's `Boot` in registration order → call each module's `Routes` in registration order |
| `Run` | Start the HTTP server on `http.addr`, blocking until ctx is canceled or the server fails |
| `Shutdown` | Gracefully shut down the HTTP server → call each module's `Shutdown` in reverse order → close queue → cache → redis → database → log |

The `serve` command simply calls these four steps in order. Without the command line (in tests, for example), call them yourself:

```go
a, err := app.New(app.Options{
	ConfigFile: "config/config.yaml",
	Modules:    []app.Module{article.Module()},
})
if err != nil {
	return err
}
defer a.Shutdown(context.Background()) // call it even if Boot fails

if err := a.Boot(ctx); err != nil {
	return err
}
return a.Run(ctx)
```

### New

- All components are usable after `New` and before `Boot`.
- After the logger is created, `slog`'s default logger is set to the `app` channel (mhttpx uses the default logger to record 5xx errors).
- If it fails midway, the components already created are closed and the returned `*App` is nil, so you do not need to call `Shutdown`.
- Creating the mdb and mredis clients does not connect to the servers; an unreachable server is only found by the ping in `Boot`. Creating the queue does not check the topics in the backend either; `queue consumer run` checks them before running the consumers.

### Boot

- The database and Redis are pinged only if configured; failures return `app: ping database: ...` or `app: ping redis: ...`.
- If a module's `Boot` fails, it returns immediately: later modules are not booted, and no module registers routes.
- `Boot` can be called only once; the second call returns an error.

### Run

- When ctx is canceled it returns nil, but the server is still running; call `Shutdown` afterward to shut down gracefully. It returns an error if listening fails (`app: listen ...`) or the server fails (`app: serve: ...`).
- A request's ctx inherits the values in ctx but is not canceled with it; `Shutdown` waits for in-flight requests to finish.
- `Run` can be called only once, and not after `Shutdown`.
- `http.Server`'s own error log (such as Accept errors) is written to the `http` channel at ERROR level.

### Shutdown

- Like `http.Server.Shutdown`, ctx controls the wait time: when ctx expires, remaining connections are closed forcibly. `serve` uses `http.shutdown_timeout` (default 30s).
- Only modules whose `Boot` succeeded have `Shutdown` called: if module B's `Boot` fails, only the modules before B are shut down.
- A failed step does not stop later steps; all errors are combined with `errors.Join`.
- Safe to call multiple times; later calls return the result of the first.

## Configuration

The config file defaults to `config/config.yaml`, and `.env` defaults to the `.env` in the project root (ignored if missing). Both can be changed with the command-line `--config` and `--env-file` flags or with `Options`. The config file can use `${VAR}` and `${VAR:-default}`; for the lookup rules see [mconfig](../mconfig/README.en.md#environment-variables).

All top-level sections:

```yaml
app:                          # required
  name: shop                  # required
  env: dev                    # dev / test / prod, default prod
http:                         # defaults are used if omitted
  addr: ":8080"
  read_header_timeout: 10s
  read_timeout: 30s
  write_timeout: 30s
  idle_timeout: 120s
  shutdown_timeout: 30s       # maximum wait for graceful shutdown; must be greater than 0
  request_timeout: 0s         # when greater than 0, sets a deadline on every request's ctx
log: { ... }                  # mlog.Config; with no output configured, logs go to the console
lang: { ... }                 # mlang.Config; if omitted, the source and default languages are both en
tenant: { ... }               # mtenant.Config; tenant middleware is mounted only when configured
database: { ... }             # mdb.Config
redis: { ... }                # mredis.Config
cache: { ... }                # mcache.Config; redis must be configured when the redis driver is used
queue: { ... }                # mqueue.Config; required when a module returns consumers
article: { ... }              # the module's own config section; the section name is the module name
```

| Section | When omitted | Docs |
| --- | --- | --- |
| `app` | Error `app: section is required` | This document |
| `http` | All defaults | This document |
| `log` | Output to the console | [mlog](../mlog/README.en.md) |
| `lang` | Source and default languages are both `en`, and only `en` is supported | [mlang](../mlang/README.en.md#configuration) |
| `tenant` | No tenant middleware | mtenant package |
| `database` | `a.DB` is nil, and `/readyz` does not check the database | [mdb](../mdb/README.en.md#configuration) |
| `redis` | `a.Redis` is nil, and `/readyz` does not check Redis | mredis package |
| `cache` | `a.Cache` is nil | [mcache](../mcache/README.en.md#configuration) |
| `queue` | `a.Queue` is nil; an error if a module returns consumers | [mqueue](../mqueue/README.en.md#config) |

A section with no values (such as `tenant: {}`) counts as not configured.

### http section

| Key | Default | Description |
| --- | --- | --- |
| `addr` | `:8080` | Listen address, required |
| `read_header_timeout` | `10s` | Timeout for reading request headers; 0 means no limit |
| `read_timeout` | `30s` | Timeout for reading the whole request; 0 means no limit |
| `write_timeout` | `30s` | Timeout for writing the response; 0 means no limit |
| `idle_timeout` | `120s` | Idle timeout for keep-alive connections; 0 means no limit |
| `shutdown_timeout` | `30s` | Maximum wait for graceful shutdown; must be greater than 0 |
| `request_timeout` | `0s` | When greater than 0, `mhttpx.Timeout` sets a deadline on every request's ctx; 0 means none |

No timeout can be negative.

### Validation

Top-level sections can only be core sections and module names; any other section name returns `ErrUnknownSection`, so a misspelled section is never silently ignored. Section name checks and every section's decode and validation errors are returned all at once:

```text
$ go run ./cmd/shop config check
Error: app: unknown config section "artcle"
app.name: required
app.env: invalid env "staging", must be dev, test or prod
http.shutdown_timeout: must be positive
```

For each component section's validation rules, see that package's documentation. For module sections only the section name is checked; the module validates the content itself.

## Routes and middleware

The middleware a request passes through, outermost first:

| Order | Middleware | Applies to |
| --- | --- | --- |
| 1 | `mhttpx.RequestID` | All requests |
| 2 | `Translator.Middleware` (language negotiation) | All requests |
| 3 | `mhttpx.AccessLog`, `http` channel | All requests |
| 4 | `mhttpx.Recoverer`, `http` channel | All requests |
| 5 | `mhttpx.Timeout`, when `http.request_timeout` > 0 | All requests |
| 6 | `mtenant.Middleware`, when a `tenant` section is configured | Module routes only |
| 7 | Middleware a module `Use`s on its own group | That module's routes only |

Language negotiation sits before `Recoverer`, so the 500 returned for a panic can also use the negotiated language. For middleware details see [mhttpx](../mhttpx/README.en.md#middleware) and [mlang](../mlang/README.en.md#language-negotiation).

### 404 and 405

- A request with no matching route returns 404, and a path that exists with the wrong method returns 405. Both are problem JSON, with `title` translated into the request's language.
- Per RFC 9110, 405 lists the methods the path supports in the `Allow` header, such as `Allow: GET, PUT`.
- Sub-routers a module builds with `r.Route` or `r.Mount` inherit these two handlers too.

### Tenants

When a `tenant` section is configured, module routes identify the tenant first:

```yaml
tenant:
  resolvers: [header, subdomain]   # tried in order: header, subdomain, query, path
  required: true                   # return 400 if no tenant can be identified
  header: x-tenant-id              # default x-tenant-id, case-insensitive
  base_domain: example.com         # required when subdomain is used
```

- The identified tenant ID is put into the request's ctx (`mtenant.IDFromContext`) and added to every log line of that request (`x-tenant-id`).
- If the identified tenant ID is invalid, or no tenant can be identified when `required: true`, it returns 400 with `detail` set to `Invalid or missing tenant` (in Chinese, "租户无效或缺失"); the specific reason goes only to the log:

```json
{"type":"about:blank","title":"Bad Request","status":400,"detail":"Invalid or missing tenant","instance":"/whoami","request_id":"..."}
```

- `/healthz`, `/readyz`, and unmatched routes (404) do not go through the tenant middleware.
- Identification methods that need business functions, such as login credentials or custom domains, cannot be built from config; when needed, a module mounts `mtenant.Middleware` on its own group.

### Health checks

| Path | Checks | Purpose |
| --- | --- | --- |
| `GET /healthz` | None; returns 200 as long as the process is alive | Liveness probe |
| `GET /readyz` | Pings the database and Redis (only if configured); 200 if all pass, otherwise 503 | Readiness probe |

```json
{"status":"ok","checks":{"database":"ok","redis":"ok"}}
```

```json
{"status":"fail","checks":{"database":"ok","redis":"dial tcp 127.0.0.1:6379: connect: connection refused"}}
```

A failed item's value is the error text, which may contain internal addresses, so do not expose either path to the public internet. For the response format and timeouts see [mhttpx](../mhttpx/README.en.md#health-checks).

## Translations

`New` loads translations in the order below, and later ones override earlier ones:

1. mhttpx's built-in translations (HTTP status text, request body and authentication errors);
2. mvalid's built-in translations (validation messages);
3. app's built-in translations (`translations/zh-CN.toml`: the tenant error messages; the [built-in commands' text](#command-line-language) is in the same file);
4. each module's `Translations`, in registration order;
5. the project root's `translations/`, if it exists.

So to change a translation (from the framework or a module), write the same source text in the project's `translations/<language>.toml`:

```toml
# translations/zh-CN.toml
["Not Found"]
other = "页面不存在"
```

For how to write translatable text and language negotiation, see [mlang](../mlang/README.en.md).

## Command line

`Main` runs the root command returned by `Command`; on error it prints the error to stderr and exits with status 1. The root command's name is the executable's name.

```text
$ go build -o shop ./cmd/shop && ./shop --help
Application built with drugox

Usage:
  shop [flags]
  shop [command]

Available Commands:
  completion  Generate the autocompletion script for the specified shell
  config      Inspect the configuration
  help        Help about any command
  job         List and run the modules' jobs
  lang        Manage interface translations
  migrate     Run and inspect the database migrations
  module      Inspect the registered modules
  queue       Run the consumers and inspect the queue
  route       Inspect the registered routes
  serve       Start the HTTP server
  version     Print the application and drugox versions

Flags:
      --config string     config file (default "config/config.yaml")
      --env-file string   env file, ignored if it does not exist (default ".env")
  -h, --help              help for shop
```

| Command | Description | Creates components |
| --- | --- | --- |
| `serve` | `New` → `Boot` → `Run`; shuts down gracefully on SIGINT or SIGTERM | Yes |
| `lang extract` | Extracts translatable text from source and writes it into the modules' and project's translation files | No |
| `config check` | Loads and validates the config and prints the effective config, with sensitive values redacted | No |
| `module list` | Lists the modules in registration order and checks module names and `Requires` | No |
| `route list` | Lists all routes sorted by path, with the modules that registered them | Yes, without starting HTTP |
| `job list` | Lists all jobs in module registration order | No |
| `job run <module>:<job>` | Runs a job once, for the system scheduler to call | Yes, without starting HTTP |
| `migrate status` | Lists the migration status of each target database | Yes, without `Boot` |
| `migrate up` | Applies the pending migrations | Yes, without `Boot` |
| `queue topic list` | Lists the declared topics and their status in the backend | Yes, without `Boot` |
| `queue topic create` | Creates the named topics, or with `--all` every declared topic that does not exist | Yes, without `Boot` |
| `queue consumer list` | Lists the consumers and the topics they use | Yes, without `Boot` |
| `queue consumer lag` | Lists the consumers' lag on each partition | Yes, without `Boot` |
| `queue consumer run` | Runs the consumers and stops gracefully on SIGINT or SIGTERM | Yes, without starting HTTP |
| `queue dead-letter list` | Lists how many dead letters each consumer has pending | Yes, without `Boot` |
| `queue dead-letter show` | Shows dead letters | Yes, without `Boot` |
| `queue dead-letter replay` | Moves dead letters back to the consumer's first retry topic to handle them again | Yes, without `Boot` |
| `queue dead-letter skip` | Marks dead letters as handled without handling them | Yes, without `Boot` |
| `version` | Prints the application, drugox, and Go versions | No |
| Module commands | See [Module commands](#module-commands) | Yes, without starting HTTP |

### Command-line language

The built-in commands' help, notes, and their own error messages come in English and Simplified Chinese (`en`, `zh-CN`). The language uses the same settings as the [drugox command line](../cmd/drugox/README.en.md#cli-language); the first one that is set wins:

1. The `DRUGOX_LANG` environment variable, such as `DRUGOX_LANG=en ./shop --help`;
2. The default language saved with `drugox lang set zh-CN`;
3. The system language: `LC_ALL`, `LC_MESSAGES`, or `LANG`, then the system language settings on macOS and Windows;
4. English.

A value that is not a supported language is skipped without an error. Unlike drugox, an application has no `--lang` flag: `lang extract` and module commands may have their own `--lang`.

```text
$ DRUGOX_LANG=zh-CN ./shop queue consumer run
错误：用消费者名或 --all 写明要运行哪些消费者
$ DRUGOX_LANG=en ./shop queue consumer run
Error: app: say which consumers to run with their names or --all
```

Not translated, the same in every language:

- The headers and cells of tables (`module list`, `route list`, `queue consumer lag`, and so on), the fields of `queue dead-letter show`, and the output of `config check` and `version`: scripts parse them.
- The example commands in the help, the help of the `completion` subcommands, and flag parsing errors (such as `unknown flag: --x`).
- Errors a command does not produce itself: errors from loading the config, `New`, `Boot`, and the components stay in English; only the leading `Error:` is translated.
- Logs.

Set `DRUGOX_LANG=en` to keep the output in English in scripts and CI; containers usually have no language set and get English anyway.

This language covers the built-in commands only. `mlang.T(cmd.Context(), ...)` in a module command translates to the configured `lang.default_language`, see [Module commands](#module-commands); HTTP responses negotiate the language per request. The project's `translations/` does not override the built-in commands' text either.

### serve

- On SIGINT or SIGTERM it calls `Shutdown` with `http.shutdown_timeout`; a further signal during shutdown exits immediately with the default behavior.
- If `Boot` or `Run` fails it still calls `Shutdown`, and the returned error includes both errors.

### config check

Loads the config file and `.env`, expands `${VAR}`, checks section names, and validates all sections. On success it prints the effective config as YAML (with defaults filled in for `app` and `http`); on failure it returns non-zero:

```text
$ go run ./cmd/shop config check
# config/config.yaml: ok
app:
    env: dev
    name: shop
article:
    page_size: 20
database:
    default:
        default:
            driver: mysql
            dsn: root:******@tcp(127.0.0.1:3306)/shop?parseTime=true
http:
    addr: 127.0.0.1:8080
    idle_timeout: 2m0s
    read_header_timeout: 10s
    read_timeout: 30s
    request_timeout: 0s
    shutdown_timeout: 30s
    write_timeout: 30s
...
```

Redaction rules:

- Non-empty values whose key contains `password`, `secret`, or `token` (case-insensitive) are replaced with `******`; lists are judged by the key they are under;
- For string values whose key contains `dsn`, only the password inside is replaced with `******`. Both URL form (`redis://user:secret@host/0`) and MySQL form (`user:secret@tcp(host:3306)/db`) are supported.

`config check` does not create components or connect to the database or Redis, so it suits checking config before a release.

### module list

Lists the modules passed to `Main` in registration order, which is also the order `Boot` and `Routes` are called in:

```text
$ go run ./cmd/shop module list
NAME     REQUIRES  PROVIDES                    COMMANDS
user     -         translations, boot, routes  -
article  user      translations, boot, routes  article
```

| Column | Content |
| --- | --- |
| `NAME` | The module name |
| `REQUIRES` | The modules in `Requires` |
| `PROVIDES` | Which fields the module sets: `translations`, `boot`, `routes`, `jobs`, `shutdown`, in the order the lifecycle uses them |
| `COMMANDS` | The names of the commands `Commands` adds to the root command |

Empty columns show `-`. After listing, it checks module names and `Requires` the same way `New` does; if there is a problem, the list is still printed, then an error is returned with a non-zero exit code. With no modules registered it prints `no modules registered` to standard error.

`module list` does not read the config or create components, so it runs without a config file. It lists the modules registered in `main.go`; a module that was generated but not added to `main.go` does not appear.

### route list

Like module commands, it first does `New` and `Boot` (without starting HTTP), then walks the root router with `chi.Walk` and lists every route sorted by path and method, including the built-in `/healthz` and `/readyz`:

```text
$ go run ./cmd/shop route list
METHOD  PATH                  MODULE
POST    /admin/articles/      article
DELETE  /admin/articles/{id}  article
GET     /articles             article
GET     /articles/{id}        article
*       /files/*              article
GET     /healthz              -
GET     /readyz               -
GET     /users/{id}           user
```

- `PATH` is the full path, with the `r.Route` prefix already joined. `r.Post("/", ...)` inside `r.Route("/admin/articles", ...)` is `/admin/articles/`; `/admin/articles` without the trailing slash reaches it too.
- Routes registered with `Handle` or `HandleFunc`, and plain handlers attached with `Mount`, match every method and are merged into one line with method `*`; when `Mount` attaches a chi router, the routes inside it are listed.
- `MODULE` is the module that registered the route; built-in routes show `-`. `route list` walks the routes before and after each module's `Boot` and `Routes`, and the routes that appear count as that module's, so routes a module registers directly on `a.Router` in `Boot` are recognized too.
- Only the routes in effect are listed: if the same method and path is registered twice, there is one line naming the module that registered it first, and the replacement does not show.
- `Boot` pings the database and Redis in the config; if they cannot be reached, no routes are listed and an error is returned.
- Logs go to standard output by default, so logs that modules write in `Boot` mix with the list; for clean output, set the console log output to `stream: stderr`.

### job list and job run

`job list` lists the [jobs](#module-jobs) of all modules in module registration order: the full job name `<module>:<job>` and the description, with `-` for a missing description. Like `module list`, it does not read the config and runs without a config file:

```text
$ go run ./cmd/shop job list
NAME                  DESCRIPTION
user:purge            Delete users removed 30 days ago
article:clean_drafts  -
```

`job run <module>:<job>` first does `New` and `Boot` like a module command (without starting HTTP), runs the job once, then calls `Shutdown`:

```text
$ go run ./cmd/shop job run article:clean_drafts
time=... level=INFO msg="job started" channel=job job=article:clean_drafts
time=... level=INFO msg="deleted drafts" channel=article count=3 job=article:clean_drafts
time=... level=INFO msg="job finished" channel=job duration=206.125µs job=article:clean_drafts
```

- One log record each for start, end and failure, on the `job` log channel, with the `duration`; the job's ctx carries `job=<module>:<job>` and `a.Lang`, so records the job logs through its ctx carry `job` too.
- When the job returns an error or panics, it logs `job failed` and `job run` exits with status 1, so the scheduler can alert. Panics are recovered and logged with the stack.
- SIGINT and SIGTERM cancel the job's ctx, and the job should return soon; after it returns, `Shutdown` runs as usual.
- The job name must be the full name; `clean_drafts` alone is not found. An unknown job returns an error without starting the application. If `Boot` fails, the job is not run.

### migrate status and migrate up

Both commands run the [migrations](#database-migrations) in `Options.Migrations`, doing `New` but not `Boot`: modules' `Boot` may need the tables the migrations create. Both accept `--group`, `--conn` and `--database` to narrow the scope. A group has a single sequence, so you cannot run just one module's migrations.

`migrate status` lists the migration status of each target database. It only reads and does not create the history table:

```text
$ go run ./cmd/shop migrate status
TARGET                       DRIVER  VERSION  LATEST  PENDING
default.default              mysql   000002   000003  000003
business.cluster_1.tenant_1  mysql   -        000001  000001
```

| Column | Content |
| --- | --- |
| `TARGET` | The target database `<group>.<conn>[.<database>]`; a connection with registered databases (`db_names`) has one row per database |
| `DRIVER` | The target's dialect, which decides which `.<driver>.sql` is used |
| `VERSION` | The number of the last applied migration, `-` if none has run |
| `LATEST` | The largest number in the migration files |
| `PENDING` | The pending numbers; `ahead of files` when the database is newer than the code (`VERSION` is larger than `LATEST`) |

`migrate up` applies all pending migrations in order and logs one record on the `migrate` channel for each:

```text
$ go run ./cmd/shop migrate up
time=... level=INFO msg="mmigrate applied" channel=migrate group=default conn=default database="" version=3 module=article file=000003_20261212_add_articles_slug.article._.sql duration=12.3ms
```

- It stops at the first error, which names the target, number, file and statement, and exits non-zero; fix it and run again to continue from the failed migration.
- **No lock**: several processes running it on the same database conflict. Run it once as a step of the deployment, not in every replica's start command.
- On SIGINT or SIGTERM it stops between two migrations.
- After a new tenant's database is added to `db_names` in the configuration, run it for that database only: `migrate up --group business --database tenant_6`.
- If `Options.Migrations` is `nil`, it prints `no migrations registered` to standard error and does not read the configuration. It fails when there is no `database` section.

### queue commands

The `queue` subcommands work on the [queue](../mqueue/README.en.md) of the configuration's `queue` section and fail when there is no `queue` section. `queue topic list`, `queue topic create`, `queue consumer list`, `queue consumer lag` and the `queue dead-letter` subcommands only run `New`, without `Boot`; `queue consumer run`, like `job run`, runs `New` and `Boot` (without starting HTTP) and `Shutdown` at the end. When deploying, run `migrate up` → `queue topic create --all` → `serve` and `queue consumer run`, in that order.

`queue topic list` lists the topics declared in `queue.topics`, sorted by name, with their status in the backend:

```text
$ go run ./cmd/shop queue topic list
NAME                  CONNECTION  ROLE         CONSUMER    PARTITIONS  RETENTION  STATUS
order_created         default     topic        -           12          168h       ok
order_mail_dlq        default     dead_letter  order_mail  3           720h       ok
order_mail_retry_10s  default     retry        order_mail  3           24h        missing
```

| Column | Content |
| --- | --- |
| `ROLE` | `topic` for a business topic, `retry` for a retry topic, `dead_letter` for a dead letter topic |
| `CONSUMER` | The consumer a retry or dead letter topic belongs to; `-` for business topics |
| `PARTITIONS`, `RETENTION` | The partitions and retention in the configuration; a retention of 0 shows as `forever` |
| `STATUS` | `ok`; `missing` when the backend does not have it; `mismatch: <partitions in the backend> partitions` when the partitions differ from the configuration |

`queue topic create (--all | topic...)` creates topics in the backend. It changes the backend, so the topics to create must be spelled out: give topic names, or use `--all` to create every topic declared in `queue.topics` that does not exist in the backend yet. One of the two is required and they cannot be combined, like `queue consumer run`.

```bash
queue topic create --all                                                # create every declared topic that does not exist yet; run this one on deployment
queue topic create order_created                                        # create only this one, with the connection and partitions in the config
queue topic create order_created --partitions 12                        # the same, with the partitions spelled out; fails when they differ from the config
queue topic create order_refunded --connection default --partitions 6   # a topic not in the config yet: say the connection and partitions, add it to the config afterwards
```

| The topic | Result |
| --- | --- |
| In the config, not in the backend | Created as configured. `--connection` and `--partitions`, when given, must equal the config; otherwise the command fails and creates nothing |
| Not in the config | `--partitions` is required; `--connection` can be left out when `queue.connections` has only one connection. A name alone is an error, so a mistyped name does not create a stray topic |
| Already in the backend, same partitions | Left as it is; when it was named, a `topic ... already exists ...` line is printed |
| Already in the backend, other partitions | The existing topic is not changed and the command exits non-zero |

`--connection` and `--partitions` describe the one topic named, so they go with exactly one topic name. Commands handed to ops or a DBA carry both, so the command itself says what it creates; when the config and the command disagree the command fails instead of creating a topic that does not match the config.

After creating declared topics the command prints a line for each one, then lists the topics it worked on like `queue topic list`, and exits non-zero if one of them still does not match the configuration, such as an existing topic with other partitions. Existing topics are left as they are, so `--all` can run on every deployment:

```text
$ go run ./cmd/shop queue topic create --all
created topic order_mail_retry_10s on connection default, partitions: 3
NAME                  CONNECTION  ROLE         CONSUMER    PARTITIONS  RETENTION  STATUS
order_created         default     topic        -           12          168h       ok
order_mail_dlq        default     dead_letter  order_mail  3           720h       ok
order_mail_retry_10s  default     retry        order_mail  3           24h        ok
```

For a topic that is not in the config yet the command only prints the result, with a reminder on stderr to add it to `queue.topics`: the application reads and writes declared topics only, and `queue topic list` lists declared topics only, so this command's own output is what tells whether it was created; running it again prints `already exists`. The retention in the config is not needed: both drivers create a topic from its name and partitions alone.

```text
$ go run ./cmd/shop queue topic create order_refunded --connection default --partitions 6
created topic order_refunded on connection default, partitions: 6
topic order_refunded is not declared in queue.topics: declare it with connection default and partitions 6 before the application uses it
```

The database driver needs its tables first, created by a migration; see [mqueue](../mqueue/README.en.md#the-database-driver). The kafka driver does not create topics by default; operators create them with Kafka's tools, and tests and local development can turn on `create_topics` on the connection; see [mqueue](../mqueue/README.en.md#the-kafka-driver). Connections whose driver does not create topics (kafka without `create_topics`) are skipped with a `skipped: ...` line on stderr, which is not a failure, and their topics are still checked afterwards: the command exits non-zero if ops have not created them yet or their partitions differ. So a project that uses both database and kafka still runs `queue topic create --all` on deployment: it creates the database topics and checks the Kafka ones. Creating a topic that is not in the config on such a connection fails.

`queue consumer list` lists the consumers that modules register, sorted by name, with the topics they use; it does not read the backend:

```text
$ go run ./cmd/shop queue consumer list
NAME        CONNECTION  TOPICS         RETRY                     DEAD_LETTER
order_mail  default     order_created  10s:order_mail_retry_10s  order_mail_dlq
```

`TOPICS` holds the subscribed topics, separated by commas; `RETRY` holds the retry topics in config order as `<delay>:<retry topic>`; `-` means no retry or no dead letter topic.

`queue consumer lag [consumer...]` lists the lag of the consumers, all of them by default, on every partition of the topics they subscribe to and of their retry topics. `COMMITTED` is the committed position, `-` when nothing has been committed yet; `LAG` is the number of messages after it not handled yet:

```text
$ go run ./cmd/shop queue consumer lag order_mail
CONSUMER    TOPIC                 PARTITION  COMMITTED  LAG
order_mail  order_created         0          1523       0
order_mail  order_created         1          -          12
order_mail  order_mail_retry_10s  0          -          0
```

`queue consumer run (--all | consumer...)` runs the named consumers, or all of them with `--all`, until SIGINT or SIGTERM, and logs on the `queue` channel:

```text
$ go run ./cmd/shop queue consumer run --all
time=... level=INFO msg="consumer started" channel=queue consumer=order_mail
time=... level=INFO msg="consumer group rebalanced" channel=queue queue_connection=default member=8546875f890d52d2 assigned="[order_created/0 order_created/1 order_mail_retry_10s/0]" revoked=[] consumer=order_mail
```

- Either consumer names or `--all` is required, and not both: with neither it fails, so a forgotten name never turns into running all consumers. This matches the `--all` of `queue dead-letter replay` and `skip`.
- It is a long-running process deployed apart from `serve`, such as its own container or systemd service; several instances of the same consumer share its partitions.
- Before running, it checks the topics the consumers use and fails without handling any message if one is missing or its partitions differ from the configuration.
- On a signal it stops reading new messages, finishes and commits the messages being handled (at most `handle_timeout`), then runs `Shutdown`; a second signal during the graceful stop exits at once.
- It fails when no module returns consumers, and returns `mqueue.ErrConsumerNotFound` for an unknown consumer name.

The `queue dead-letter` subcommands show and handle the consumers' dead letters. Each consumer with a dead letter topic has a cursor on it: the dead letters before it are handled (replayed or skipped), the ones after it are pending. Handled dead letters are not deleted; they expire by the dead letter topic's `retention`, see [mqueue](../mqueue/README.en.md#dead-letters).

`queue dead-letter list [consumer...]` lists the cursors of the consumers with a dead letter topic, all of them by default, on each partition of their dead letter topic. `HANDLED` is the last handled position, `-` before any was handled; `PENDING` is how many are pending:

```text
$ go run ./cmd/shop queue dead-letter list
CONSUMER    TOPIC           PARTITION  HANDLED  PENDING
order_mail  order_mail_dlq  0          1        0
order_mail  order_mail_dlq  1          -        3
```

`queue dead-letter show <consumer>` shows the pending dead letters in order of partition and position, at most 10 by default (`--limit`, 0 for all), and `--partition` picks partitions; with a single `--partition`, `--position` shows the dead letter at that position, handled or not. Content that is not UTF-8 is written as `base64:...`:

```text
$ go run ./cmd/shop queue dead-letter show order_mail --limit 1
order_mail_dlq partition 1 position 0
  time:     2026-12-12T15:24:48.410+08:00
  origin:   order_created partition 1 position 1523 at 2026-12-12T15:24:43.292+08:00
  attempts: 2
  error:    smtp: mailbox unavailable
  tenant:   shop_1
  key:      order:1001
  header:   trace_id: 4bf92f3577b34da6
  value:    {"id":1001}
showing 1 of 3 pending dead letters, use --limit to see more
```

`queue dead-letter replay <consumer>` writes pending dead letters to the consumer's first retry topic; the running consumer handles them again after that retry's delay, through the remaining retries if they fail, and back to the dead letter topic in the end. A consumer without a retry topic cannot replay. `queue dead-letter skip <consumer>` only marks dead letters as handled. Both need `--all` or `--limit n` (the first n in order of partition and position), `--partition` picks partitions, and they print how many were handled on each partition and the position reached:

```text
$ go run ./cmd/shop queue dead-letter replay order_mail --limit 2
replayed 2 dead letters of order_mail to order_mail_retry_10s
PARTITION  COUNT  HANDLED
1          2      1
```

- The cursor moves after each batch of 100. SIGINT or SIGTERM aborts the run: the batch being written does not move the cursor and waits for the next run with the rest, as do dead letters that arrive meanwhile.
- They only run `New`, without `Boot`, and can be used while the consumers run.
- They return `mqueue.ErrConsumerNotFound` for an unknown consumer, `mqueue.ErrNoDeadLetterTopic` for a consumer without a dead letter topic, and `mqueue.ErrDeadLetterNotFound` when there is no dead letter at `--position`.

### lang extract

```bash
go run ./cmd/shop lang extract --src . --module-root internal/module --lang zh-CN,ja --prune
```

| Flag | Default | Description |
| --- | --- | --- |
| `--src` | `.` | Directory to scan |
| `--module-root` | `internal/module` | Directory that holds the modules |
| `--lang` | All languages in `lang.languages` except the source language | Languages to generate translation files for |
| `--prune` | `false` | Remove entries no longer used in code |

It scans the source for `mlang.T`, `TC`, and `FormatPlural`. Text under `<module-root>/<module>/` is written to `<module-root>/<module>/translations/<language>.toml`, and text outside modules is written to the project's `translations/<language>.toml`. Existing translations are kept, new text is written as empty placeholders, and comments in the files are not preserved:

```text
$ go run ./cmd/shop lang extract
internal/module/article/translations/zh-CN.toml: 1 added, 1 kept, 0 obsolete, 0 pruned
```

The config is read only when `--lang` is not given; if the config has only the source language, it prints `no target languages` and returns. For the scanning rules and warnings see [mlang](../mlang/README.en.md#extract-translation-text).

### version

```text
$ go run ./cmd/shop version
app:    example.com/shop (devel)
drugox: (devel)
go:     go1.27.0
```

Versions come from build info (`debug.ReadBuildInfo`): `app` is the main module's path and version, and `drugox` is the version of drugox among the dependencies (the replacement's, if there is a `replace`). With `go run`, or a `replace` pointing at a local directory, it shows `(devel)`.

## Drivers

app blank-imports the drivers that ship with the framework, so you can write the matching `driver` in the config directly:

| Package | Config |
| --- | --- |
| `mdb/mysql` | `database.<group>.<name>.driver: mysql` |
| `mcache/memory` | `cache.bins.<name>.driver: memory` |
| `mcache/redis` | `cache.bins.<name>.driver: redis` |
| `mcache/null` | `cache.bins.<name>.driver: null` |
| `mqueue/database` | `queue.connections.<name>.driver: database` |

Other database drivers need cgo or extra dependencies; when you use them, blank-import them yourself in `main.go`:

```go
import (
	_ "github.com/qq1060656096/drugox/mdb/postgres"
	// _ "github.com/qq1060656096/drugox/mdb/sqlserver"
	// _ "github.com/qq1060656096/drugox/mdb/oracle"
	// _ "github.com/qq1060656096/drugox/mdb/sqlite"
)
```

For each driver, see [mdb](../mdb/README.en.md#drivers).

## Not provided

| Not implemented | Reason and alternative |
| --- | --- |
| Automatic module discovery (scanning the `modules/` directory) | Modules are listed explicitly in `Options.Modules`, so which modules are used is clear at a glance in `main.go` |
| Hooks and event subscribers | `Boot`, `Routes`, and `Shutdown` are called only in registration order; modules collaborate by calling each other's exported functions directly |
| Enabling a module's dependencies automatically when enabling it | `Requires` only checks and reports what is missing; add the modules to `main.go` yourself |
| Enabling and uninstalling modules at runtime | Modules are fixed at compile time; changing the module list means editing `main.go` and recompiling |
| Job scheduling (running every module's jobs at once, running jobs after a request ends, a global lock) | Each job runs on its own, with its run time in crontab or a Kubernetes CronJob; a job that needs a lock takes it itself |
| Processing queues as part of scheduled jobs | Consumers run in the long-running `queue consumer run` process and handle messages as they arrive |
| Rolling back an applied migration, uninstalling modules | Migrations only go forward; to undo a change, add a new migration. Modules are fixed at compile time and are not uninstalled |

## Error handling

| Error | When |
| --- | --- |
| `ErrInvalidModule` | A module name is invalid, duplicated, or collides with a core config section |
| `ErrUnmetRequirement` | A module in `Requires` is not registered or is registered after the module, or a module requires itself |
| `ErrUnknownSection` | The config has a top-level section that is neither a core section nor a module name |
| `mconfig.ErrNotFound` | The config file does not exist |

Check them all with `errors.Is`. Config errors returned by `New` are combined with `errors.Join` and may contain several at once:

```go
_, err := app.New(opts)
if errors.Is(err, app.ErrUnknownSection) {
	// the config has a misspelled section name
}
```

Errors that modules return from `Boot` and `Shutdown` are wrapped as `app: boot module <name>: ...` and `app: shutdown module <name>: ...`, and you can get the original error with `errors.Is` and `errors.As`.

`Command` and `Main` panic when a module command collides with a built-in command. Error text returned by this package starts with `app:`, such as `app: ping database: ...` and `app: listen :8080: ...`; errors returned by components keep their own prefixes.

## API overview

| Name | Description |
| --- | --- |
| `Main(opts)` | Runs the root command; on error prints the error and exits with status 1 |
| `Command(opts) *cobra.Command` | The root command: `serve`, `lang extract`, `config check`, `module list`, `route list`, `job list`, `job run`, `migrate status`, `migrate up`, `queue topic list`, `queue topic create`, `queue consumer list`, `queue consumer lag`, `queue consumer run`, `version`, and the modules' commands |
| `New(opts) (*App, error)` | Reads config, creates components on demand, wires up routes, and returns an `App` that has not been `Boot`ed |
| `Options` | Arguments of `Main`, `Command` and `New`: `ConfigFile`, `EnvFile` (in `Command`, the defaults of `--config` and `--env-file`), `Modules`, `Migrations`, `LookupEnv` |
| `App` | The application kernel: `Name`, `Env`, `Config`, `Log`, `Lang`, `DB`, `Redis`, `Cache`, `Queue`, `Router`, `Modules` |
| `(*App).Boot(ctx) error` | Pings dependent services and calls the modules' `Boot` and `Routes` in registration order |
| `(*App).Run(ctx) error` | Starts the HTTP server and blocks until ctx is canceled |
| `(*App).Shutdown(ctx) error` | Shuts down the HTTP server, modules, and components |
| `(*App).Handler() http.Handler` | The assembled root router; hand it to `httptest` in tests |
| `Module` | Module declaration: `Name`, `Requires`, `Translations`, `Boot`, `Routes`, `Shutdown`, `Commands`, `Jobs`, `Consumers` |
| `HTTPConfig` | The `http` section |
| `EnvDev`, `EnvTest`, `EnvProd` | Values of `app.env` |
| `ErrInvalidModule` | A module name is invalid |
| `ErrUnmetRequirement` | A module's requirements are not met |
| `ErrUnknownSection` | An unknown top-level config section |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/app
```

## Testing

```bash
go test ./app/...
```

`example_test.go` has a complete example module (translations, `Boot`, `Routes`, `Shutdown`, `Commands`, `Jobs`). `ExampleMain`, `ExampleNew`, and `ExampleCommand` need a config file, so they are only compiled, not run.

The integration tests check `/readyz` and the Redis cache, and need MySQL and Redis:

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/?parseTime=true' \
DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 \
go test -tags integration ./app/...
```

When the environment variables are not set, the related tests are skipped.

Test a module with `New` → `Boot` → `Handler` → `Shutdown`, without starting an HTTP server:

```go
func TestArticle(t *testing.T) {
	a, err := app.New(app.Options{
		ConfigFile: "testdata/config.yaml",
		EnvFile:    "testdata/.env",
		Modules:    []app.Module{article.Module()},
		LookupEnv:  func(string) (string, bool) { return "", false }, // do not read system environment variables
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, a.Shutdown(context.Background())) })
	require.NoError(t, a.Boot(t.Context()))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/articles/2", nil)
	req.Header.Set("Accept-Language", "zh-CN")
	a.Handler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), "文章不存在")
}
```

- The project's `translations/` is looked up relative to the current directory; tests run in the package directory, so use `t.Chdir` to switch to the project root when needed.
- `New` replaces `slog`'s default logger, so parallel tests affect each other.
