# Chapter 8 Connecting a legacy system: consuming an existing Kafka

[简体中文](08-existing-kafka.md) | English

The library has had a lending system for years. Whenever a book is returned, it writes a message to its own Kafka. The API that gives readers reward points has existed for a long time too, on the internal network only. Now returning a book should add points automatically, and only the part between Kafka and the API is missing. This chapter uses the `legacy` example to add it as a separate consumer process, without changing a line of the old system.

Skip this chapter if you have no legacy system to connect.

## Goal

- Consume messages another system writes to an existing Kafka, without affecting its own consumers.
- Call an internal API for each message, and tell failures worth retrying from those that go straight to the dead letters.
- Lose no messages while the API is down, and carry on once it is back.
- Replace the example's Kafka and API with your own.

## Prerequisites

- Chapter 3 (message queues): consumer groups, retries, dead letters and the `queue` commands.
- Docker: the example uses it to start a Kafka in place of the old system's.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-legacy --example legacy --mod-path example.com/library
   cd library-legacy
   cp .env.example .env
   make up        # start Kafka
   make init      # create the topics and consumer groups
   ```

2. Follow the steps in the "Example: legacy" section of the generated project's `README.en.md`:
   - write returned loans straight to Kafka: the reader gets the points, and a duplicate message adds them only once;
   - the API rejects a reader who is not registered, and the message goes to the dead letters; after registering the reader, replaying it succeeds;
   - while the old system is down, the consumer retries in place and carries on by itself once it is back.

3. Read the configuration: declaring an existing topic. The `queue` section of `config/config.yaml`:
   - `legacy_returns` is the old system's topic; `partitions` and `retention` are its actual values. There is only a consumer group and no producer.
   - `group_id: loanpoints.award` is a new consumer group, so it and the old system's own consumers each get every message.
   - `auto_offset_reset: latest` handles only loans returned from now on. With `earliest`, every message still retained would call the API.
   - `attempts: 10` and `backoff: 1s` decide how long the API may be down before messages become dead letters: the wait doubles each time and adds up to about 8.5 minutes.

4. Read the code: decoding. `LoanReturned` in `internal/module/loanpoints/entry/consumer.go` declares only the fields it needs and ignores the others. The old system decides the format, so empty messages, messages that cannot be decoded and messages with missing fields all return `mqueue.Permanent`: they go straight to the dead letters and do not hold up the messages after them.

5. Read the code: calling the API. `HandleLoanReturned` in `internal/module/loanpoints/service/point.go` sorts the results into three kinds:

   | Result of the API | What happens |
   | --- | --- |
   | status 2xx and the reply is `{"code":0}` | success, the offset is committed |
   | 400, 413, 422 | the content is rejected and retrying is useless: straight to the dead letters |
   | cannot connect, timeout, 5xx, 401, 404, a redirect, `code` is not 0 | recovers once the API or the configuration is fixed: retried in place, then to the dead letters when the attempts run out |

   Two things are easy to get wrong. The status code is not enough: many old APIs return 200 for failures too, so also check `code` in the reply. And do not follow redirects: when a login has expired, the API may redirect to a login page that returns 200, and the message would count as handled.

6. Make sure the API deduplicates. Messages are delivered at least once: if the API added the points but its reply timed out, or the consumer exited before committing the offset, the same message is handled again. The example's API deduplicates by `loan_id`. If yours cannot, add that first, or record the handled `loan_id`s in your own database to reduce duplicates.

7. Switch to your own Kafka and API. Follow "To connect a real legacy system" in the generated project's `README.en.md`, and get it working in a test environment first. When you go live:
   - Check with `queue topic list` that you can see the existing topic, then create only the dead letter topic with `queue topic create loanpoints.award.dlq`. Do not use `--all`: if the topic name is misspelled, it creates an empty topic.
   - Set the starting offsets with `queue consumer create --all` before you start `queue consumer run --all`: messages written between the two steps are not missed.
   - The consumer has no HTTP port, so there is no `/readyz` to configure. Set an alert on the log message `message moved to dead letter topic`: it means a message needs someone's attention.

## Expand your understanding

- **Taking over from the old system's consumer, read-only accounts, transactional messages and large messages**: see [mqueue: consuming an existing Kafka](../../mqueue/README.md#消费已有的-kafka) (in Chinese).
- **Going faster**: a partition handles one message at a time, so at most as many API calls run at once as the topic has partitions. If the API is slow, make the API faster first. The old system owns the partition count, and adding partitions changes which partition a key maps to, so agree on that with its owners.
- **When the API is down for a long time**: messages whose attempts run out become dead letters one by one; replay them with `queue dead-letter replay loanpoints.award --all` once it is back. If you know it will take long, stop the consumer instead: the messages stay in Kafka, and you start it again afterwards, as long as that is within the topic's retention.
- **Writing to your own database instead of calling an API**: replace `service` with writes to your own database and deduplicate with a unique key, like `bookimport` in chapter 3.
- **Permissions the account needs**: see the "权限" section of the [kafka package documentation](../../mqueue/kafka/doc.go) (in Chinese).

## Related concepts

- [mqueue: failure handling](../../mqueue/README.md#失败处理) (in Chinese): retries, `Permanent`, and what happens when the attempts run out.
- [mqueue: tenants and logs](../../mqueue/README.md#租户和日志) (in Chinese): log messages you can set alerts on.
- [Deployment: processes](../guides/deploy.md#进程) (in Chinese): running consumers separately and scaling them.

Previous: [Chapter 7 Going live](07-ship.en.md)
