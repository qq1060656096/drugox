# drugox 0.4.x

[简体中文](README.md) | English

drugox is a framework and scaffolding tool for modular Go backend services. When you generate a project, you choose the business database, cache, message queue, and whether it is multi-tenant. The default combination needs no external services. You write the business logic in modules and register them explicitly in the application entry point. The framework loads configuration, starts the modules, and releases resources on shutdown.

English versions are available for this README, the tutorials, the step-by-step examples, and the [mdb reference](mdb/README.en.md). Most other documentation is in Chinese.

## Installation

You need Go 1.27 or later and a C compiler (the SQLite driver uses cgo):

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

The first build of a generated project needs at least 2 GB of free memory. On small machines and in CI, see [signal: killed while compiling](docs/guides/troubleshooting.md#编译时报-signal-killed) (in Chinese).

New here? Read [From a small project to a big one](docs/grow/README.en.md): how a small shop grows into a big project, step by step.

To learn it from the start, begin with [Chapter 1 of the tutorial](docs/tutorial/01-run.en.md): generate the book example project and run it from the command line and over HTTP.

## Tutorial

The [tutorial](docs/tutorial/README.en.md) follows a library in its first seven chapters, from your first project all the way to going live; the last four chapters each cover a scene of their own and can be read on their own:

- [Chapter 1 Install and run the library](docs/tutorial/01-run.en.md): install the CLI, generate and run a project.
- [Chapter 2 Write your own module: reviews](docs/tutorial/02-module.en.md): `module new`, new migrations, calling another module, adding features with an AI coding assistant.
- [Chapter 3 Bulk import: message queues](docs/tutorial/03-queue.en.md): sending and consuming, idempotency, retries and dead letters, `--with-queue`.
- [Chapter 4 Lending: transactions and concurrency](docs/tutorial/04-transactions.en.md): transactions, conditional updates against over-lending, changing another module's table in a transaction.
- [Chapter 5 Availability notices: the outbox and background jobs](docs/tutorial/05-outbox.en.md): the outbox, the relay job, per-reader deduplication, `--with-job`.
- [Chapter 6 Running several branches: multi-tenancy](docs/tutorial/06-multitenancy.en.md): resolving tenants, choosing the database by tenant, opening a new branch, splitting a module by tenant.
- [Chapter 7 Going live](docs/tutorial/07-ship.en.md): building the image, checking the configuration, running migrations, starting the service, graceful shutdown.
- [Chapter 8 Connecting a legacy system: consuming an existing Kafka](docs/tutorial/08-existing-kafka.en.md): generating a module that only consumes messages in an empty project (the `empty` profile), calling an internal API, retries, dead letters and replays.
- [Chapter 9 A WeCom bot: answering questions with an agent CLI on your machine](docs/tutorial/09-wecom-bot.en.md): asking in the terminal, connecting to WeCom, switching the documents and the agent CLI, running the CLI as another user when you go live.
- [Chapter 10 From a small project to a big one](docs/grow/README.en.md): follow a small shop and add what is needed whenever a problem comes up, writing about 100 lines of business code yourself. It is an example of its own and a good first read:
  - [1. The shop opens](docs/grow/01-small.en.md): generate the project and its first module; create, read, update and delete come for free.
  - [2. Existing callers](docs/grow/02-versions.en.md): add a `/v2` API while the old one keeps working.
  - [3. More visitors](docs/grow/03-cache.en.md): add a cache to the project and read products from it first.
  - [4. Taking orders](docs/grow/04-queue.en.md): add a message queue, and let the order and shipment modules work together through messages.
  - [5. One instance is not enough](docs/grow/05-scale.en.md): move to MySQL and Redis and run several instances.
- [Chapter 11 Build a SaaS from scratch](docs/saas/README.en.md): start from the installation and use the profile `saas` to build the backend of a mall used by many shops. You need not read the earlier chapters first:
  - [1. Run the project](docs/saas/01-run.en.md): install, generate the project, and get to know the shared database, the business databases and the eight modules.
  - [2. Shops sign up](docs/saas/02-register.en.md): register the business databases and sign up three shops, which go to two databases.
  - [3. Log in](docs/saas/03-login.en.md): get a token, renew it, log out, disable a shop.
  - [4. Goods: each shop its own](docs/saas/04-goods.en.md): two shops in the same table do not see each other; how a request gets from the token to its own data.
  - [5. Add your own module: customers](docs/saas/05-module.en.md): generate a module, put it into the business databases, and require a login.
  - [6. Open apps](docs/saas/06-apps.en.md): make the customers an app that shops have to open, with paid apps opened by the platform.
  - [7. Employees and roles](docs/saas/07-employees.en.md): give a clerk an account; only administrators manage employees and open apps.
  - [8. Add a business database](docs/saas/08-database.en.md): add one when the others fill up, and new shops go there.
  - [9. Go live](docs/saas/09-ship.en.md): move to MySQL, replace the secret, run two instances, and what to add before going live.
- [Profiles](cmd/drugox/README.md#创建项目): the nine projects `drugox new --profile` can start from. `empty` is an empty project with no business modules, and the default when you leave out `--profile`; `hello` is the smallest project, with only HTTP, configuration, logging and translations and no database; `saas` is a starter for a SaaS, with tenant sign-up, login, employees and roles, apps and goods; `wecom-bot` is a WeCom bot that answers questions with an agent CLI on your machine; the other five are book examples, in order from the basics to multi-tenancy. The run steps are in the generated project's `README.en.md`.

## Component reference

The README in each package directory explains how to use the package. For functions and types, see `go doc` or pkg.go.dev.

| Component | What it does |
| --- | --- |
| [drugox CLI](cmd/drugox/README.md) | Generates projects, modules and migrations; used only during development |
| [app](app/README.md) | The application kernel: registers modules, orders startup and shutdown, and has built-in commands (`serve`, `migrate`, `queue`, `job` and more) |
| [mconfig](mconfig/README.md) | Loads configuration files and environment variables |
| [mlog](mlog/README.md) | Logs by channel on top of slog; one entry can go to several outputs |
| [mdb](mdb/README.en.md) | Manages pools by group and connection name, passes database sessions and transactions through context, and supports shared pools across tenant databases |
| [mmigrate](mmigrate/README.md) | Runs SQL migrations per database group |
| [mredis](mredis/README.md) | Manages Redis clients by name, standalone or cluster |
| [mcache](mcache/README.md) | Manages caches by bin, optionally isolated per tenant |
| [mqueue](mqueue/README.md) | Message queues: sending, consuming, retries and dead letters |
| [mjob](mjob/README.md) | Jobs that run to completion, scheduled by the system scheduler |
| [mhttpx](mhttpx/README.md) | A uniform way to write HTTP handlers, with errors as problem details; serves static files |
| [mvalid](mvalid/README.md) | Validates by `validate` tags, with translatable messages |
| [mlang](mlang/README.md) | Translates UI text and negotiates the request language |
| [mtenant](mtenant/README.md) | Middleware that resolves the tenant ID from requests |

## Operations

- [Deployment and operations](docs/guides/deploy.md): building, configuration, deployment order, health checks, multiple instances, databases for new tenants.
- [Upgrading drugox](docs/guides/upgrade.md): upgrading a project to a new version of drugox.
- [Troubleshooting](docs/guides/troubleshooting.md): errors during installation, building, startup, migrations, multi-tenancy and message queues.

## Design

- [Architecture overview](docs/architecture.md): how the parts fit together, how a module is layered, and how the tenant travels from the request to the database.
- Each component describes its scope and limitations in its README. See [app](app/README.md#不做的事), [mdb](mdb/README.en.md#scope-and-limitations), [mcache](mcache/README.md#不做的事), [mqueue](mqueue/README.md#不做的事), [mjob](mjob/README.md#不做的事), [mhttpx](mhttpx/README.md#不做的事), [mlang](mlang/README.md#不做的事), [mlog](mlog/README.md#不做的事), [mredis](mredis/README.md#不做的事), [mtenant](mtenant/README.md#不做的事).

## Contributing

- [AGENTS.md](AGENTS.md): conventions for code, comments and documentation.
- [templates](templates/README.md): where the profiles and the module template live, how they are generated, and how to check them after changes.
- Run `go test ./...` in the repository root before you commit. After you push to GitHub, [CI](.github/workflows/ci.yml) also checks formatting and runs `go vet` and the end-to-end tests.

## Getting help

Check [troubleshooting](docs/guides/troubleshooting.md) first. If you find no answer, or you found a bug, ask on [GitHub Issues](https://github.com/qq1060656096/drugox/issues). Include the output of `drugox version` and `go version`, and the steps that reproduce the problem.

## License

[Apache License 2.0](LICENSE)
