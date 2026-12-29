# Chapter 3 Bulk import: message queues

[简体中文](03-queue.md) | English

The library registers books in batches. The HTTP endpoint only sends each book to a queue as one message, and a consumer registers them one by one. This chapter uses the `queue` profile to follow a message from sending to consuming, retries, the dead letter queue and replay, and then adds a queue to your own module.

## Goal

- Know how a message is sent and consumed, and how it is retried, dead-lettered and replayed after a failure.
- Know why consuming must be idempotent, and how the example makes it so.
- Add a queue to your own module with `--with-queue`.

## Prerequisites

- drugox, installed in chapter 1.
- No Kafka needed: the example uses the database as the queue backend (`--queue database`), and messages are stored in the SQLite file `runtime/queue.db`.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-queue --profile queue --mod-path example.com/library
   cd library-queue
   make init      # run migrations, create topics and consumer groups
   ```

   Capabilities a profile needs are added automatically: the `queue` profile adds `--queue database`.

2. Follow the steps in the "Example" section of the generated project's `README.en.md`:
   - first run only `make run`, without a consumer, submit three books, and see the messages wait in the queue with `queue status`;
   - then run `make consumer` in another terminal: two spellings of the same book register one book, and the invalid one goes to the dead letter queue;
   - finally handle the dead letters with `queue dead-letter show`, `skip` and `replay`.

3. Read the code: sending. `ImportBooks` in `internal/module/bookimport/service/book_import.go` turns each book into an `mqueue.Message` whose key is the normalized ISBN, and sends them all synchronously in one call (`producer.Send`). When it returns, the messages are stored in the queue, so the endpoint returns `accepted`, not how many books were registered. Messages with the same key go to the same partition and are handled in order. `bookimport` has no `biz` of its own, so `ImportBooks` checks the size of the batch (1 to 100 books) itself; it does not check the books, which is left to the `biz` of the book module when the messages are consumed. The producer is looked up by name in `Boot` in `module.go`: `a.Queue.MustConnection("main").Producer("bookimport")`.

4. Read the code: consuming. `Consumers` in `module.go` returns `[]app.Consumer`, handing the consumer group `book.importer` to the `BookImport` method of `entry.Consumer`. `entry/consumer.go` decodes the message, calls `HandleBookImport` in the service, and decides what to do from the returned error:
   - a message that cannot be decoded, or an invalid book: wrapped in `mqueue.Permanent`, not retried, sent straight to the dead letter queue;
   - other errors (such as a failed database write) are returned as they are and retried in place according to the group's `attempts` and `backoff`; when attempts run out, the message goes to the dead letter queue.

5. Read the code: idempotency. The same message may be delivered more than once, for example when the process exits after handling a message but before committing the offset. `HandleBookImport` builds the book module's `biz.RegisterBookParams` from the book and calls its `RegisterBookIfAbsent`, which validates the book first and does nothing when the ISBN is already registered. So redelivery and dead letter replay never register a book twice or overwrite a registered book. For when messages repeat and the other way to deduplicate, see [mqueue: duplicates and idempotency](../../mqueue/README.md#重复和幂等) (in Chinese).

6. Read the configuration. The `queue` section of `config/config.yaml` declares under the connection `main`:
   - the topic `book.import` (3 partitions) and the dead letter topic `book.importer.dlq`;
   - the producer `bookimport`;
   - the consumer group `book.importer`. Its `attempts: 5`, `backoff: 1s` and `on_exhausted: dead_letter` decide what happens on failure.

7. Add an order module to `library-queue`. Stop the consumer from step 2 first. After generating the module, leave the consumer stopped until you have checked the backlog. Restart it to load the new consumer group.

   ```bash
   drugox module new order --with-queue
   make init                                   # create the orders table, the topic and the consumer group
   go run ./cmd/app order create --name Desk   # sends a created event after saving
   go run ./cmd/app queue status               # order.audit: LAG = 1
   make consumer                               # in another terminal; the log has msg="order created" ... id=1
   ```

   `--with-queue` does the following:
   - adds the topic `order.created`, the dead letter topic `order.audit.dlq`, the producer `order` and the consumer group `order.audit` under the queue connection `main` in `config/config.yaml`, leaving the existing configuration and comments as they are;
   - `service/event.go`: defines the event `OrderCreatedEvent` and sends it after the record is saved;
   - `entry/consumer.go` and `Consumers` in `module.go`: register the consumer group `order.audit`.

   In the first terminal, run `go run ./cmd/app queue status` again and check that `order.audit` has zero lag. `app` binds `mdb.Default` when it calls the consumer. If `HandleOrderCreated` in `service/event.go` needs to write to the database, pass its `ctx` to the use case so the repository can call `mdb.Default.DB(ctx)`.

## Expand your understanding

- **The event is sent after the record is saved**: if sending fails, the record is already saved but the request reports an error. A client that disconnects at this point does not stop the send, which waits at most `delivery_timeout`. When both the write and the message must succeed, use the outbox from chapter 5.
- **Handle a topic in an existing module**. For example, create the shipping module with `drugox module new shipment`. Running `drugox module consumer add shipment --connection main --topic order.created --group shipment.create` adds the handler, its registration and the configuration to the module, see [drugox CLI: add a consumer to an existing module](../../cmd/drugox/README.md#给已有的模块加消费处理) (in Chinese). For a complete example, see [From a small project to a big one: add a module and a message queue](../grow/04-queue.en.md).
- **Sending messages, or one more event, from a module that already exists**: add what `--with-queue` adds above. For the files to change and what to add to the configuration, see [drugox CLI: add an event to an existing module](../../cmd/drugox/README.md#给已有的模块加事件) (in Chinese). The easiest way to do this is to hand it to an AI coding assistant, see [Chapter 2: Expand your understanding](02-module.en.md#expand-your-understanding).
- **Failure handling and dead letters**: `attempts`, `backoff`, `on_exhausted`, and how to show, replay and skip dead letters, see [mqueue: failure handling](../../mqueue/README.md#失败处理), [mqueue: dead letters](../../mqueue/README.md#死信) and [app: queue commands](../../app/README.md#queue-命令) (in Chinese).
- **The consumer is a separate process**: `serve` does not consume messages. Run consumers separately with `queue consumer run`, and scale them apart from the HTTP service. Within one consumer group, no more processes work at once than there are partitions, see [Deployment: processes](../guides/deploy.md#进程) (in Chinese). When a process is killed, another one takes over its partitions only after `session_timeout` (45 seconds), see [mqueue: who takes over when a process exits](../../mqueue/README.md#进程退出后谁接手) (in Chinese).
- **Switching to Kafka**: generate the project with `--queue kafka`; the code does not change, see [mqueue: drivers](../../mqueue/README.md#驱动) (in Chinese). To consume a topic written by another system, see [chapter 8](08-existing-kafka.en.md).
- **The tenant travels with the message**: the project in this chapter is not split by tenant. In a multi-tenant project (chapter 6), when sending, the tenant ID in ctx is written to the message's `x-tenant-id` header; when handling, it is put back into ctx.

## Related concepts

- [mqueue: objects](../../mqueue/README.md#对象) (in Chinese): connections, producers, consumers and consumer groups.
- [mqueue: configuration](../../mqueue/README.md#配置) (in Chinese)
- [Architecture: the application kernel and modules](../architecture.md#应用内核和模块) (in Chinese): when `Consumers` is called.

Previous: [Chapter 2 Write your own module: reviews](02-module.en.md) · Next: [Chapter 4 Lending: transactions and concurrency](04-transactions.en.md)
