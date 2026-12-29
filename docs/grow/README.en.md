# From a small project to a big one

[简体中文](README.md) | English

This is chapter 10 of the [tutorial](../tutorial/README.en.md), in five steps. You can read it on its own.

When a project starts, it is enough that it runs. As more people use it and the business grows, you add one thing after another. This example goes all the way: it starts from a small shop that only manages its products, adds what is needed whenever a problem comes up, and ends with three modules (products, orders and shipments), two HTTP instances and two consumers on MySQL and Redis.

From start to finish you write about 100 lines of business code, and nothing you have written has to be thrown away.

| Step | What happened | What you add | Code you write | Afterwards |
| --- | --- | --- | --- | --- |
| [1. The shop opens](01-small.en.md) | You need a place to manage the products | A project and a product module | None | 1 module, 1 process, SQLite |
| [2. Existing callers](02-versions.en.md) | The new app wants a new format, and the old app must keep working | A `/v2` API | About 40 lines | No change |
| [3. More visitors](03-cache.en.md) | The same product is read from the database again and again | An in-process cache | About 40 lines | No change |
| [4. Taking orders](04-queue.en.md) | An order has to be shipped, and the code for these things should not get mixed up | Two modules, orders and shipments, and a message queue | About 20 lines | 3 modules, 2 processes |
| [5. One instance is not enough](05-scale.en.md) | You need several instances, which SQLite and an in-process cache cannot serve | MySQL and Redis | None | 3 modules, 4 processes |

## Before you start

- You need Go 1.27 or later and a C compiler. The first four steps need nothing else; step 5 needs Docker.
- Every step continues from the one before, so follow them in order.
- Run the commands in the root of the project (`shop/`). `...` in the output stands for parts left out.

Start with [step 1](01-small.en.md).

## Keep growing

After the five steps, find the chapter of the tutorial for what comes up next:

| What happened | What to do |
| --- | --- |
| An order has to record the product, the quantity and the amount | Add fields and a migration, see [chapter 2](../tutorial/02-module.en.md) |
| A product must not be oversold | Transactions and conditional updates, see [chapter 4](../tutorial/04-transactions.en.md) |
| An order was saved, but its message was not sent | The outbox, see [chapter 5](../tutorial/05-outbox.en.md) |
| Something has to run on a schedule, such as resending or reconciling | Background jobs, see [chapter 5](../tutorial/05-outbox.en.md) |
| Several shops use the system, each with its own data | A database per tenant, see [chapter 6](../tutorial/06-multitenancy.en.md); a SaaS with registration and login, see [Build a SaaS from scratch](../saas/README.en.md) |
| You exchange messages with other systems | Kafka, see [chapter 8](../tutorial/08-existing-kafka.en.md) |
| You go live | See [chapter 7](../tutorial/07-ship.en.md) and [deployment and operations](../guides/deploy.md) (in Chinese) |

Previous: [Chapter 9 A WeCom bot: answering questions with an agent CLI on your machine](../tutorial/09-wecom-bot.en.md) · Next: [Chapter 11 Build a SaaS from scratch](../saas/README.en.md)
