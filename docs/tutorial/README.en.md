# drugox tutorial

[简体中文](README.md) | English

The first seven chapters of this tutorial follow a library: you start by registering the first book and go on to message queues, transactions and multi-tenancy, then go live. The last four chapters each move to another scene: a separate consumer for an old mall, a WeCom bot that answers questions, a small shop whose project grows into a big one, and a SaaS built from scratch. Each chapter ends with a project that runs.

To see first how a project grows step by step, start with [Chapter 10 From a small project to a big one](../grow/README.en.md): it starts from a small shop that only manages its products and adds what is needed whenever a problem comes up. It and the other chapters do not depend on each other.

To build a SaaS, go straight to [Chapter 11 Build a SaaS from scratch](../saas/README.en.md): it starts from the installation, covers only the profile `saas`, and does not need the other chapters either.

## Who it is for

People who write Go and want to build backend services with drugox. You do not need to read the component reference first: wherever a component comes up, the chapter links to it.

## How to read it

Read the first seven chapters in order. In chapters 1 and 2 you generate a project and write a module yourself. From chapter 3 to chapter 7, each chapter uses one book example: run the example by following the generated project's README, read its code, then apply what you learned to your own module. Chapter 8 starts from an empty project (the `empty` profile) and chapter 9 from a WeCom bot (the `wecom-bot` profile); neither of them continues the previous chapters, so you can read them on their own.

Chapters 10 and 11 are longer: each has its own table of contents and is split into parts that follow one another. They start from an empty project or from the installation, so you can read them on their own too.

Chapters 1 to 9 have the same sections:

- **Goal**: what you can do when you finish the chapter.
- **Prerequisites**: what you need first.
- **Steps**: what to do, in order, and what you should see.
- **Expand your understanding**: related things you do not need to follow the steps.
- **Related concepts**: documents that explain how things work.

## Conventions

- Run commands in the root of the generated project, the directory with the project's `go.mod`.
- `go run ./cmd/app` runs the application during development; in production you run the compiled program with the same subcommands.
- The default language of a generated project is zh-CN, so command output is in Chinese. HTTP messages follow the request's `Accept-Language`.
- `...` in output stands for the parts left out.

Apart from the tutorial and the root README, the documentation, including the component reference linked from here, is in Chinese.

## Contents

| Chapter | Profile | What you learn |
| --- | --- | --- |
| [Chapter 1 Install and run the library](01-run.en.md) | `lite` | Install the CLI, generate and run a project, the command line and HTTP |
| [Chapter 2 Write your own module: reviews](02-module.en.md) | `lite` | `module new`, the four layers of a module, new migrations, calling another module |
| [Chapter 3 Bulk import: message queues](03-queue.en.md) | `queue` | Sending and consuming, idempotency, retries, dead letters |
| [Chapter 4 Lending: transactions and concurrency](04-transactions.en.md) | `standard` | Transactions, concurrency control |
| [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md) | `standard-queue` | Transactional outbox, background jobs, recovering from failures |
| [Chapter 6 Running several branches: multi-tenancy](06-multitenancy.en.md) | `tenant-db` | Identifying tenants, a database per tenant, isolation by tenant |
| [Chapter 7 Going live](07-ship.en.md) | `lite` | Building the image, running the deployment steps in order |
| [Chapter 8 Connecting a legacy system: consuming an existing Kafka](08-existing-kafka.en.md) | `empty` (an empty project) | `module new --consume`, consuming messages written by another system, calling an internal API, losing nothing while it is down; skip it if you do not need it |
| [Chapter 9 A WeCom bot: answering questions with an agent CLI on your machine](09-wecom-bot.en.md) | `wecom-bot` | Receiving questions over a WebSocket connection, queueing them, consumers that run an agent CLI and answer, one connection per bot, running the CLI as another user |
| [Chapter 10 From a small project to a big one](../grow/README.en.md) | `empty` (an empty project) | How a project grows: a `/v2` API, a cache, modules that work together through messages, several instances on MySQL and Redis; in five steps |
| [Chapter 11 Build a SaaS from scratch](../saas/README.en.md) | `saas` | Shops that sign up and log in, several shops in one business database that do not see each other, adding your own module, opening apps, managing employees and roles, adding a business database, going live; in nine parts |
