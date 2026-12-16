# drugox documentation

[简体中文](README.md) | English

Find the documentation by what you want to do. The reference is the README in each package directory, kept next to the code and changed with it; this page only points to it, and holds a few guides that span packages (`guides/`). The commands in the guides run in the root of the generated project.

## Getting started

| To do | Where to look |
| --- | --- |
| Install the command line and run a first project | [Quick start](../README.en.md#quick-start-run-a-book-example), [Install](../cmd/drugox/README.en.md#install) |
| Choose the database, cache, message queue and tenant databases | [Choose the capabilities](../README.en.md#choose-the-capabilities), [Create a project](../cmd/drugox/README.en.md#create-a-project) |
| Learn from the book examples, from the basics to multi-tenancy | [Book examples](../README.en.md#book-examples) |
| Keep only some built-in commands in the generated app | [Only some built-in commands](../cmd/drugox/README.en.md#only-some-built-in-commands) |
| First see how the parts fit together | [Architecture overview](architecture.en.md) |
| Look up an error | [Troubleshooting](guides/troubleshooting.en.md) |

## Developing modules

| To do | Where to look |
| --- | --- |
| Generate a module and add a message queue, a background job or tenants | [Develop business modules](../README.en.md#develop-business-modules), [Add a module and a migration](../cmd/drugox/README.en.md#add-a-module-and-a-migration) |
| Add modules in projects on other databases or with tenant databases; name, register and configure modules | [Add modules to different projects](guides/modules-in-projects.en.md) |
| Add a message queue to a module you already generated | [Add a message queue to an existing module](guides/add-queue.en.md) |
| Have an AI coding assistant add an API, commands, jobs or a resource to an existing module | [Let an AI coding assistant add features to an existing module](guides/ai-assistant.en.md) |
| Call another module from a new module | [Call the book module from a new module](guides/call-another-module.en.md) |
| Module names, requirements, configuration, routes, commands, jobs and consumers | [app: Modules](../app/README.en.md#modules) |
| Write HTTP endpoints, validate input, translate messages | [mhttpx](../mhttpx/README.en.md), [mvalid](../mvalid/README.en.md), [mlang](../mlang/README.en.md) |
| Change the tables and write migrations | [Migration files](../mmigrate/README.en.md#migration-files), [app: Database migrations](../app/README.en.md#database-migrations) |
| Read and write the cache | [mcache](../mcache/README.en.md) |

## Multi-tenancy

| To do | Where to look |
| --- | --- |
| Choose tenants in a shared database or a database per tenant | [Add modules to different projects](guides/modules-in-projects.en.md), the `saas` example |
| How the tenant travels from a request to the database | [Architecture overview: From the request to the tenant's database](architecture.en.md#from-the-request-to-the-tenants-database) |
| Take the tenant from a request header, a subdomain or the login credentials | [app: Tenants](../app/README.en.md#tenants), [mtenant](../mtenant/README.en.md) |
| Choose the database by tenant and register new tenant databases | [mdb: Multi-tenancy](../mdb/README.en.md#multi-tenancy), [Deployment and operations: A new tenant's database](guides/deploy.en.md#a-new-tenants-database) |

## Message queues and jobs

| To do | Where to look |
| --- | --- |
| Configure connections, topics, producers and consumer groups | [mqueue: Config](../mqueue/README.en.md#config) |
| Send and consume, retry on failure | [Sending](../mqueue/README.en.md#sending), [Consuming](../mqueue/README.en.md#consuming), [Failure handling](../mqueue/README.en.md#failure-handling) |
| List, replay and skip dead letters | [mqueue: Dead letters](../mqueue/README.en.md#dead-letters), [app: queue commands](../app/README.en.md#queue-commands) |
| Lose neither the database write nor the message | The `plus` example (an outbox), see [Book examples](../README.en.md#book-examples) |
| Write background jobs and run them on a schedule | [mjob](../mjob/README.en.md), [app: Module jobs](../app/README.en.md#module-jobs), [job list and job run](../app/README.en.md#job-list-and-job-run) |

## Deployment and operations

| To do | Where to look |
| --- | --- |
| The whole path from building and configuring to going live, and what to watch with several instances | [Deployment and operations](guides/deploy.en.md) |
| Move a project to a newer drugox | [Upgrading drugox](guides/upgrade.en.md) |
| Check the configuration and see where environment variables come from | [config check](../app/README.en.md#config-check), [mconfig: Environment variables](../mconfig/README.en.md#environment-variables) |
| Apply migrations | [migrate status and migrate up](../app/README.en.md#migrate-status-and-migrate-up) |
| Create topics and consumer groups, run consumers | [app: queue commands](../app/README.en.md#queue-commands), [mqueue: Command line](../mqueue/README.en.md#command-line) |
| Health checks | [app: Health checks](../app/README.en.md#health-checks) |
| Ship an app with only some commands, and migrate with a build that has all of them | [Attaching only the built-in commands you need](../app/README.en.md#attaching-only-the-built-in-commands-you-need) |
| Log levels, channels and outputs | [mlog](../mlog/README.en.md) |
| Errors at startup, in migrations or when consuming | [Troubleshooting](guides/troubleshooting.en.md) |

## Command line

| To do | Where to look |
| --- | --- |
| The `drugox` commands: create projects, generate modules and migrations, list the examples | [drugox command line](../cmd/drugox/README.en.md) |
| The app's built-in commands: serve, migrate, queue, job and the others | [app: Command line](../app/README.en.md#command-line) |
| See what a command would do without changing anything (`--dry-run`) | [Dry runs](../cmd/drugox/README.en.md#dry-runs) |
| Tell in a script whether a command succeeded | [Exit codes](../cmd/drugox/README.en.md#exit-codes) |
| Show the command line in Chinese or English | [drugox: CLI language](../cmd/drugox/README.en.md#cli-language), [app: Command-line language](../app/README.en.md#command-line-language) |

## Component reference

| Component | What it is for |
| --- | --- |
| [app](../app/README.en.md) | The application kernel: registers modules, orders startup and shutdown, provides the built-in commands |
| [mconfig](../mconfig/README.en.md) | Loads config files and environment variables |
| [mlog](../mlog/README.en.md) | Logs by channel on top of slog, one record to several outputs |
| [mdb](../mdb/README.en.md) | Manages database pools by group and connection; tenant databases can share a pool |
| [mmigrate](../mmigrate/README.en.md) | Applies SQL migrations by database group |
| [mredis](../mredis/README.en.md) | Manages Redis clients by name, single node or cluster |
| [mcache](../mcache/README.en.md) | Manages caches by bin, optionally isolated per tenant |
| [mqueue](../mqueue/README.en.md) | Message queues: sending, consuming, retries and dead letters |
| [mjob](../mjob/README.en.md) | Jobs that run to completion, scheduled by the system scheduler |
| [mhttpx](../mhttpx/README.en.md) | One way to write HTTP handlers, with errors as problem details |
| [mvalid](../mvalid/README.en.md) | Validates by `validate` tags, with translatable messages |
| [mlang](../mlang/README.en.md) | Translates UI text and negotiates the request language |
| [mtenant](../mtenant/README.en.md) | Middleware that finds the tenant ID in a request |
| [templates](../templates/README.en.md) | The scaffold's project skeleton, module template and book examples |

## Background and design

| To learn | Where to look |
| --- | --- |
| How the parts fit together and how a module is layered | [Architecture overview](architecture.en.md) |
| The stages of an app from start to exit | [app: Lifecycle](../app/README.en.md#lifecycle) |
| What each component deliberately leaves out | [app](../app/README.en.md#not-provided), [mqueue](../mqueue/README.en.md#not-done), [mdb](../mdb/README.en.md#not-provided), [mjob](../mjob/README.en.md#what-it-does-not-do) |
| How the scaffold generates projects and modules from the skeleton | [templates: Generation rules](../templates/README.en.md#generation-rules) |
| Conventions for contributing to drugox | [AGENTS.md](../AGENTS.md) (in Chinese), [templates: Checks after a change](../templates/README.en.md#checks-after-a-change) |
