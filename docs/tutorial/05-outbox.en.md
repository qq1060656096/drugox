# Chapter 5 Availability notices: the outbox and background jobs

[简体中文](05-outbox.md) | English

A reader can subscribe when every copy is on loan. When a copy comes back, the library records the return and a pending event together. This chapter uses `standard-queue` to show how to retry publication and avoid duplicate notices, then adds a job to your own module.

## Goal

- Commit the return and its outbox event in one transaction. Publish the event after commit.
- Keep one notification record per reader and event even if the event is delivered more than once.
- Resend events that were not sent with a background job, and know how jobs are scheduled.

## Prerequisites

- Chapter 3 (message queues) and chapter 4 (transactions).
- The profile adds `--queue database`.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-standard-queue --profile standard-queue --mod-path example.com/library
   cd library-standard-queue
   make init
   ```

2. Follow the steps in the "Example" section of the generated project's `README.en.md`:
   - run `make run` in one terminal and `make consumer` in another;
   - one reader borrows the only copy, two readers subscribe to the book, and after the return each of them gets one notice;
   - then rehearse three failures: resending after some readers failed, replaying a dead letter, and relaying from the outbox.

3. Read the code: why an outbox. The `order` module in chapter 3 sends its event after the record is saved; when saving succeeds and sending fails, the record is in the database but the event is lost. `standard-queue` writes the event in the same transaction as the return:
   - `ReturnBook` in `lending/service/lending.go` starts a transaction with `mdb.Default.Transaction` and passes the callback’s `txCtx` to the lending use case and to `Hook.Returned`.
   - the notice repository calls `mdb.Default.DB(ctx)` to get the same transaction and writes the return event to the outbox table `notice_outbox` (`noticeRepo.AddOutbox`), which commits or rolls back with the return.

4. Read the code: send after commit, relay what was not sent. After the transaction commits, the hook's `Committed` sends the event to the topic `notice.available` right away. A failed send does not affect the return; the event stays in the outbox and the job `notice:relay` sends it later. Set `notice.publish_after_commit` to `false` in the configuration to only write the outbox and leave all sending to the job:

   ```bash
   go run ./cmd/app notice outbox                # events not sent yet
   go run ./cmd/app job run notice:relay         # send them, then exit
   ```

   The job is defined in `Jobs` in `module.go`. In production, schedule it with crontab or a Kubernetes CronJob.

5. Read the code: how the two modules connect. Lending does not depend on notice. `cmd/app/main.go` registers `lending.Module(notice.ReturnHook)`, and lending creates the hook with this function in `Boot`. Only lending reads and writes its own tables; notice writes only its own tables, inside the transaction the hook receives.

6. Read the code: per-reader deduplication. The consumer group `notice.notifier` handles an event by calling `NotifySubscribers` in `biz`:
   - `NoticeService.saveNotification` starts a separate transaction for each reader. The repository’s `SaveNotification` calls `mdb.Default.DB(ctx)` to join it, writes the notification and marks the subscription as notified. The unique key on `(event_id, reader_id)` prevents a second record for the same reader and event. An external SMS provider would also need an idempotency key.
   - it handles only the subscriptions that were waiting at the return. The return stores the highest ID among the subscriptions waiting for the book in the event (`last_subscription_id`), and handling leaves subscriptions with a higher ID alone: an event may be handled much later (a retry, a replayed dead letter), and a subscription made in the meantime waits for the next return. If the old event closed it, its reader would miss the notice of that next return.
   - when sending to some reader fails, it returns an error and the whole message is retried or goes to the dead letter queue. On retry or replay only the readers not yet notified remain.

   Run the outbox, retry and replay tests. A crash after publishing and before recording `sent_at` can cause the relay to publish the same event again.

   ```bash
   go test -count=1 -v ./internal/module/notice/service -run 'Test(Outbox|PartialFailure|ReplayOldEvent)$'
   ```

7. Add a background job to your own module:

   ```bash
   drugox module new order --with-job
   make init
   go run ./cmd/app job list                       # order:purge_inactive
   go run ./cmd/app job run order:purge_inactive   # run once, then exit
   ```

   The job is registered in `Jobs` in `module.go`, named `<module>:<job>`. The generated job deletes records that have been inactive for more than 30 days, 500 at a time. When the job fails, `job run` exits with a non-zero code, so the scheduler can raise an alert.

## Expand your understanding

- **mqueue does not send inside transactions**: the business makes sure nothing is lost between the write and the send with a local outbox table, for the reasons in [mqueue: what it does not do](../../mqueue/README.md#不做的事) (in Chinese).
- **Writing and scheduling jobs**: job names, logs, and crontab and Kubernetes CronJob setups, see [mjob](../../mjob/README.md), [app: module jobs](../../app/README.md#模块任务) and [app: job list and job run](../../app/README.md#job-list-和-job-run) (in Chinese).
- **Job processes in production**: each scheduled run starts a process that exits when done, see [Deployment: processes](../guides/deploy.md#进程) (in Chinese).
- **One waiting subscription per reader**: subscribing again returns the existing one. This does not rely on checking first and inserting afterwards, since two requests arriving together would both find nothing; it relies on the unique index `uk_subscriptions_waiting` (`reader_id`, `book_id`, `closed_id`): `closed_id` is 0 while waiting and becomes the subscription's own ID once notified, so at most one subscription is waiting and any number are closed. See `SaveSubscription` in `data`.
- **Events in the outbox**: `go run ./cmd/app notice outbox --all` also lists events already sent; `sent_at` is when each was sent.

## Related concepts

- [mqueue: failure handling](../../mqueue/README.md#失败处理) (in Chinese): in-place retries and dead letters.
- [mjob](../../mjob/README.md) (in Chinese): jobs that run to completion and are scheduled by the system scheduler.

Previous: [Chapter 4 Lending: transactions and concurrency](04-transactions.en.md) · Next: [Chapter 6 Running several branches: multi-tenancy](06-multitenancy.en.md)
