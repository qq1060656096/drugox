# mqueue

[简体中文](README.md) | English

The `mqueue` package is a message queue designed around Kafka semantics, the counterpart of Drupal's Queue API: business code publishes messages to a topic, and consumers process them one by one in the background. The same code runs on different backends. Each backend is implemented by a driver that uses only that backend's native mechanisms, and no backend goes beyond what Kafka offers.

```go
import "github.com/qq1060656096/drugox/mqueue"
```

| Name | Purpose | Drupal |
| --- | --- | --- |
| `Manager` | Creates connections from the config, hands out topics, runs consumers | `QueueFactory` |
| `Topic` | Publishes messages | `QueueInterface::createItem()` |
| `Consumer` | A consumer: name, subscribed topics, handler | A `@QueueWorker` plugin |
| `Handler` | Processes one message | `QueueWorkerInterface::processItem()` |
| `Permanent(err)` | Marks an error that retrying cannot fix; the message goes straight to the dead letter topic | None |

## Status

| Part | Status |
| --- | --- |
| Common layer: config, partitioning, publishing, consume loop, commits, retries, dead letters | Done |
| Conformance suite `internal/mqueuetest` and the test-only `memory` driver | Done |
| `database` driver: SQLite, MySQL, PostgreSQL, SQL Server, Oracle | Done |
| `kafka` driver (Kafka 3.x and later) | Done |
| `app` integration: `App.Queue`, `Module.Consumers`, the `queue topic list`, `queue topic create`, `queue consumer list`, `queue consumer lag` and `queue consumer run` commands | Done |
| `queue` project template: lite plus a queue stored in SQLite, with the example consumer `webhook_process` | Done |
| `plus` project template: standard plus a queue with a Kafka and a MySQL connection, with the example consumers `webhook_process` on Kafka and `mail_deliver` on MySQL | Done |
| `saas` project template: plus with multi-tenancy; messages carry the tenant they were sent for, and consumers work on that tenant's database | Done |
| Dead letter commands: `queue dead-letter list`, `show`, `replay`, `skip` | Done |

In a drugox application you do not create the `Manager` yourself: with a `queue` section, app creates `a.Queue`, modules return their consumers from `Module.Consumers`, and the `queue consumer run` command runs them; see [app](../app/README.en.md#module-consumers). The examples below use this package directly.

## Features

- **Kafka semantics**: topics, partitions, keys, consumer groups, positions and at-least-once delivery, so switching backends needs no change to business code.
- **Ordered per key**: messages with the same key go to the same partition and are processed in the order they were published. Partitioning matches the Kafka Java client (murmur2).
- **Every consumer gets its own copy**: a topic can have several consumers, for example sending an email and updating statistics after an order is placed. Instances of the same consumer share the partitions.
- **Explicit config**: every topic declares its connection, partition count and retention in the config and is never created automatically. At startup the topics in the backend are checked against the config.
- **Failures have somewhere to go**: in-place retries, delayed retries and a dead letter topic. Every message sent to a dead letter topic is logged at error level, and the dead letter keeps the original position and the error.
- **Graceful stop**: on stop, the message being processed is finished and committed before exiting.

## Quick start

The config lives in the `queue` section:

```yaml
queue:
  connections:
    default:
      driver: database
      group: queue
  topics:
    order_created:              {connection: default, partitions: 12, retention: 168h}
    order_send_email_retry_10s: {connection: default, partitions: 3, retention: 24h}
    order_send_email_dlq:       {connection: default, partitions: 3, retention: 720h}
  consumers:
    default:
      start: earliest
      session_timeout: 45s
      handle_timeout: 30s
      attempts: 3
      backoff: 1s
      commit_interval: 1s
    order_send_email:
      retry:
        - {delay: 10s, topic: order_send_email_retry_10s}
      dead_letter_topic: order_send_email_dlq
```

Define consumers in code, publish messages and run the consumers:

```go
m, err := mqueue.New(cfg, env, []mqueue.Consumer{{
	Name:   "order_send_email",
	Topics: []string{"order_created"},
	Handler: func(ctx context.Context, msg mqueue.Message) error {
		var o Order
		if err := json.Unmarshal(msg.Value, &o); err != nil {
			return mqueue.Permanent(err) // bad content, retrying won't help
		}
		return sendEmail(ctx, o) // must be safe to run more than once
	},
}})
if err != nil {
	return err
}
defer m.Close()

// Publish: use the order number as the key so one order's messages are processed in order; it returns the partition and position written to
r, err := m.MustTopic("order_created").PublishJSON(ctx, "order:1001", order)

// Process: runs until ctx is done
err = m.Run(ctx)
```

`example_test.go` has a complete example that runs as is.

## Config

### connections

| Field | Description |
| --- | --- |
| `driver` | Driver name, required; the driver must be registered |
| Others | Driver options, decoded by the driver with `DecodeOptions`; unknown options are an error |

Only connections used by some topic are created.

### topics

| Field | Description |
| --- | --- |
| `connection` | The connection the topic lives on, required |
| `partitions` | Partition count, required, at least 1; the actual count in the backend must match |
| `retention` | Retention, required; `0` keeps messages forever. Kafka ignores it, since ops set retention when creating the topic |

Topic names start with a lowercase letter, contain only lowercase letters, digits and underscores, are at most 249 characters, and are the actual names in the backend. Every topic a consumer subscribes to, and every retry and dead letter topic, must be declared here.

Topics are never created automatically: ops create Kafka topics (for tests and local development, turn on `create_topics` on the connection and use the same command), and database topics are created with the `queue topic create` command (`Manager.CreateTopics`).

### consumers

`default` holds the defaults for all consumers. All six fields below are required in it, and it cannot have `retry` or `dead_letter_topic`. Each consumer has its own entry, named after `Consumer.Name` in code; fields left out take the default:

| Field | Description |
| --- | --- |
| `start` | Where a new consumer group starts reading: `earliest` from the oldest retained message, `latest` only messages written afterwards |
| `session_timeout` | How long an instance can go without a heartbeat before its partitions are given to other instances |
| `handle_timeout` | Timeout for processing one message; the handler's ctx carries this deadline |
| `attempts` | How many times to process in place, at least 1 |
| `backoff` | Interval between in-place retries, doubling each time, at most 1 hour; `0` retries immediately |
| `commit_interval` | How often positions are committed; `0` commits each message as soon as it is processed |
| `retry` | List of retry tiers, each `{delay, topic}`; only allowed on a consumer |
| `dead_letter_topic` | Dead letter topic, required on every consumer; `""` means no dead letter topic, so failed messages are dropped |

The consumers registered in code and the consumers in the config must match one to one; one extra or one missing on either side fails startup. All of a consumer's topics must be on the same connection. A retry or dead letter topic belongs to a single consumer: business code cannot publish to it and other consumers cannot subscribe to it.

The consumer name is the consumer group ID. It is unique across the application and has no module prefix. Don't rename a consumer once it is live: a new name is a new consumer group, which starts reading again according to `start`.

## Messages

| Field | Description |
| --- | --- |
| `Key` | Messages with the same key go to the same partition; without a key they go to each partition in turn |
| `Value` | The content; the caller picks the encoding, and `PublishJSON` uses JSON |
| `Headers` | Extra headers; they cannot start with `mqueue.` or be `x-tenant-id` |
| `Time` | The message time; a zero value at publish means now. Kafka keeps only milliseconds |
| `Topic`, `Partition`, `Position` | Set when processing: the original message's topic, partition and position |
| `Attempt` | Set when processing: which attempt this is overall, starting at 1 |

A message's key, value and all headers together may be at most `MaxMessageBytes` (1000KB). If any message is larger, `Publish` sends none of them and returns `ErrMessageTooLarge`.

### Publish results

`Publish(ctx, msgs...)` can send several messages at once and returns `[]PublishResult`, one per message in the order of `msgs`; `PublishJSON` returns one `PublishResult`. It corresponds to Kafka's `RecordMetadata`:

| Field | Description |
| --- | --- |
| `Partition` | The partition the message was written to |
| `Position` | The message's position in the partition, the same as `Message.Position` when it is processed; the driver decides the format, a decimal number for the database driver and Kafka |
| `Time` | The message time; the publish time if it was not set. Kafka keeps only milliseconds |

```go
rs, err := topic.Publish(ctx, msgs...)
if err != nil {
	return err // no results; some messages may have been written
}
for _, r := range rs {
	logger.InfoContext(ctx, "order published", slog.Int("partition", r.Partition), slog.String("position", r.Position))
}
```

There are no results on error. With the database driver, one `Publish` is one transaction and nothing is written on error; with Kafka some messages may have been written.

## Delivery guarantee

Delivery is at-least-once, and this package does not dedupe:

- `Publish` is synchronous; when it returns nil the messages are persisted. When it returns an error the messages may already be written. Whether to publish again is up to the caller, and publishing again creates duplicates.
- A position is committed only after successful processing. If the process exits before the commit, the message is processed again after restart; the longer `commit_interval` is, the more messages may be repeated.

So handlers must be safe to run more than once (idempotent), for example by checking by order number whether the email was already sent.

## Failure handling

```text
handler fails ──▶ in-place retries (attempts times, backoff doubling)
              ──▶ retry topic tier 1 (wait until write time + delay, process once)
              ──▶ ... tier N
              ──▶ dead letter topic (dropped if there is none)
```

- When the handler returns `Permanent(err)`, all retries are skipped and the message goes straight to the dead letter topic. A panic counts as one failure.
- During in-place retries the partition stays on that message. Once the message moves to a retry topic the partition moves on, so retried messages end up after later messages.
- If writing to a retry or dead letter topic fails, the write is retried with backoff (starting at 1 second, at most 1 minute). Until it succeeds the original message is not committed and the partition stays on it.
- The `Topic`, `Partition`, `Position` and `Time` the handler sees are always the original message's, in retry topics too.

Messages moved to a retry or dead letter topic carry these headers. They are left out of the `Headers` the handler sees:

| Header | Content | Retry | Dead letter |
| --- | --- | --- | --- |
| `mqueue.topic` | Original topic | Yes | Yes |
| `mqueue.partition` | Original partition | Yes | Yes |
| `mqueue.position` | Original position | Yes | Yes |
| `mqueue.time` | Original time, RFC 3339 with nanoseconds | Yes | Yes |
| `mqueue.attempts` | How many times it was processed before being moved | Yes | Yes |
| `mqueue.consumer` | The consumer that moved it to the dead letter topic | | Yes |
| `mqueue.error` | The last error, at most 1KB | | Yes |
| `x-tenant-id` | The tenant ID at publish, only if there was one; the same name as the HTTP header and the log field | Yes | Yes |

The retry and dead letter records themselves are timestamped with the write time: retries use it to compute when they are due, and Kafka uses it for retention.

## Dead letters

Each consumer with a dead letter topic has a cursor on it, the committed position of the consumer group `<consumer>.dead_letter` (`DeadLetterGroup`): the dead letters before the cursor are handled (replayed or skipped), the ones after it are pending. In a drugox application the `queue dead-letter` commands show and handle them (see [app](../app/README.en.md#queue-commands)):

```bash
queue dead-letter list                                              # pending dead letters of each consumer per partition
queue dead-letter show order_send_email --limit 20                  # the first 20 pending ones
queue dead-letter show order_send_email --partition 2 --position 41 # one dead letter, handled or not
queue dead-letter replay order_send_email --limit 1                 # try one first
queue dead-letter replay order_send_email --all
queue dead-letter skip order_send_email --partition 2 --limit 1
```

- Replaying (`replay`, `Manager.ReplayDeadLetters`) writes the dead letters to the consumer's first retry topic, and the running consumer handles them like any retry: once after that retry's delay, then through the remaining retries, and back to the dead letter topic if they still fail. Headers, tenant ID and the original topic and position are kept, and the attempts go on counting.
- A consumer without a retry topic cannot replay: dead letters go back only to topics of that consumer, never to the original topic, where the other consumers subscribed to it would handle them again. Give a consumer that needs replays at least one `retry` entry.
- Skipping (`skip`, `Manager.SkipDeadLetters`) only moves the cursor without handling them.
- Both go in order of partition and position; `--limit` counts across partitions and `--partition` picks partitions. `--all` or `--limit` is required, so nobody handles everything by accident. Dead letters that arrive meanwhile wait for the next run.
- The cursor moves to the last dead letter of each batch (100) after the batch is written: after an error or Ctrl-C, those past the cursor are not handled again and the failed batch is handled next time, possibly written twice, so handlers must be idempotent.
- Dead letters are not deleted: handled ones stay in the dead letter topic until `retention` expires them. Do not give dead letter topics a retention of `0` (forever); pick a time long enough to investigate problems, such as `720h`.
- The commands do not run the consumers and can be used while they run; replayed dead letters are handled once a consumer runs.

## Commits and stopping

Messages within a partition are processed one at a time, and processed positions are committed by `commit_interval`: with 0, each message is committed immediately; otherwise positions are committed when the interval is up, even if no new messages arrive.

Once `Run`'s ctx is done, no new messages are read. The ctx the handler receives is not canceled with it and carries only the `handle_timeout` deadline, so `Run` returns only after the message being processed is finished and committed. If a message is waiting for an in-place retry interval or a retry topic delay, it is not committed and will be processed again next time.

If one consumer fails (for example, reading from the backend fails), `Run` stops all consumers and returns the error.

## Tenants and logs

The tenant ID in ctx at publish (`mtenant.WithID`) is written to the `x-tenant-id` header (`mtenant.Key`, the same name as the HTTP header and the log field) and put back into the handler's ctx, where `mtenant.IDFromContext` can read it.

The handler's ctx has `consumer`, `topic`, `partition`, `position` and `attempt` added with `mlog.WithAttrs`, plus `x-tenant-id` when the message carries a tenant ID, so everything logged with `logger.InfoContext(ctx, ...)` carries them. The logs this package writes when handling fails or a message moves to a retry or dead letter topic carry `x-tenant-id` as well. Logs written by this package:

| Message | Level | When |
| --- | --- | --- |
| `consumer started`, `consumer stopped` | info | A consumer starts or stops |
| `consumer failed` | error | A consumer exits with an error |
| `message handling failed` | warn | The handler returns an error, with `attempt` and `error` |
| `handler panicked` | error | The handler panics, with the stack trace |
| `message moved to retry topic` | warn | Moved to a retry topic, with `retry_topic`, `retry_partition` and `retry_position` |
| `message moved to dead letter topic` | error | Moved to the dead letter topic, with `dead_letter_topic`, `dead_letter_partition` and `dead_letter_position` |
| `message dropped` | error | No dead letter topic, so the message is dropped |
| `forward message failed, retrying` | error | Writing to a retry or dead letter topic failed |
| `commit failed` | warn | Committing a position failed; it is committed later |
| `dead letters replayed`, `dead letters skipped` | info | Dead letters were replayed or skipped, with `consumer`, `count` and the count and cursor per partition; error with `error` when it failed midway |

## Drivers

A driver implements `Conn` and `Claim`, registers itself with `Register` in `init()`, and is enabled with a blank import. Drivers handle only reading, writing and consumer groups; partitioning, retries, dead letters and headers are all done by `mqueue`:

| Method | Contract |
| --- | --- |
| `Conn.Publish` | Writes each record to its topic and partition; once all are persisted, sets each record's `Position` (the same as when it is read) and returns nil |
| `Conn.Consume` | Assigns partitions by consumer group and calls `ClaimFunc` once per assigned partition in a new goroutine; on revoke it cancels that ctx and waits for the call to return before handing the partition to someone else |
| `Claim.Next` | Returns the next record in order, blocking until there is one or ctx is done |
| `Claim.Commit` | Commits up to and including this position; the next read starts after it |
| `Conn.Topics`, `CreateTopics`, `Lag` | Describe and create topics, report lag; a driver that does not create topics returns `ErrUnsupported` |
| `Conn.Read` | Without joining a consumer group, reads up to n records of a partition from a position, inclusive, or from the earliest when the position is empty or deleted; returns at the end without waiting for new records |
| `Conn.CommitOffset` | Without joining a consumer group, sets a group's committed position (inclusive) on a partition; only for groups with no running members, such as the dead letter cursors |

The driver picks the position format; within a partition a later record just has to have a larger position. Drivers are verified with the conformance suite:

```go
func TestConformance(t *testing.T) {
	mqueuetest.Run(t, mqueuetest.Backend{
		Driver:  "database",
		Options: func(t *testing.T) map[string]any { return map[string]any{"group": "queue"} },
		Env:     func(t *testing.T) mqueue.Env { return mqueue.Env{DB: newTestDB(t)} },
	})
}
```

## The database driver

`mqueue/database` stores messages, consumer group positions and members in a database managed by `mdb`, with no other service needed. It supports SQLite, MySQL (8.0 or later), PostgreSQL, SQL Server (2016 or later) and Oracle (12.2 or later). SQLite suits single-machine deployments; on the other databases, processes on several machines can publish and consume together.

```go
import _ "github.com/qq1060656096/drugox/mqueue/database"
```

```yaml
database:
  queue:                         # give the queue its own group; for SQLite, its own file
    default:
      driver: sqlite
      dsn: var/queue.db?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL
queue:
  connections:
    default:
      driver: database
      group: queue
```

| Option | Description |
| --- | --- |
| `group` | The `mdb` group name, required |
| `conn` | The connection name in the group, `default` by default |
| `poll_interval` | How often to check for messages published by other processes, `200ms` by default |
| `heartbeat_interval` | How often a consumer group member renews itself and checks the assignment, `1s` by default and never more than a third of `session_timeout` |
| `cleanup_interval` | How often old messages are deleted by retention, `1m` by default |

**SQLite requirements**: the DSN must enable WAL (`_journal_mode=WAL`, so reads don't block writes), set a busy timeout (`_busy_timeout=5000`, so processes writing the same file wait their turn) and use `_synchronous=FULL` (committed transactions survive power loss). These are checked when the connection opens; if one is missing, the error says how to fix it. SQLite works on a single machine only; don't put the database file on NFS or another network file system. It uses mattn/go-sqlite3, which needs cgo.

**MySQL**: the DSN needs no extra parameters. The queue's tables can live in the same database as the business tables, or in a group of their own:

```yaml
database:
  queue:
    default:
      driver: mysql
      dsn: app:secret@tcp(127.0.0.1:3306)/app_queue
```

`sql_mode` must be strict (`STRICT_TRANS_TABLES`, the default since 5.7); otherwise a message that is too long would be truncated and written. This is checked when the connection opens. The key, value and headers are each at most 16 MiB; the records of one `Publish` are split into INSERT statements of about 1 MiB, and a single message is also limited by `max_allowed_packet`. When `Publish` returns nil the transaction has been committed; whether it survives power loss depends on MySQL's `innodb_flush_log_at_trx_commit` and `sync_binlog`, and it does when both are 1 (the default).

**PostgreSQL**: app bundles only mdb's mysql driver, so a project on PostgreSQL blank-imports mdb's postgres driver. In mdb a PostgreSQL database is a schema, and the queue's tables live in the schema that the DSN's `search_path` names (`public` when it is not set), together with the business tables or in a group of their own:

```go
import _ "github.com/qq1060656096/drugox/mdb/postgres"
```

```yaml
database:
  queue:
    default:
      driver: postgres
      dsn: postgres://app:secret@127.0.0.1:5432/app?sslmode=disable&search_path=queue
```

The transactions that publish and commit positions always use READ COMMITTED, whatever the server's `default_transaction_isolation`: under REPEATABLE READ or SERIALIZABLE, transactions publishing to the same partition at once fail with `could not serialize access`. `synchronous_commit` must not be `off`, or a crash could lose messages for which `Publish` already returned nil; this is checked when the connection opens. The key, value and headers are BYTEA, each at most 1 GiB; the records of one `Publish` are likewise split into INSERT statements of about 1 MiB.

**SQL Server**: blank-import mdb's sqlserver driver (app bundles only mysql); SQL Server 2016 or later is required. The queue's tables live in the connection's default schema (usually `dbo`), together with the business tables or in a group of their own:

```go
import _ "github.com/qq1060656096/drugox/mdb/sqlserver"
```

```yaml
database:
  queue:
    default:
      driver: sqlserver
      dsn: sqlserver://app:secret@127.0.0.1:1433?database=app_queue
```

The database's `DELAYED_DURABILITY` must not be `FORCED`, or a crash could lose messages for which `Publish` already returned nil; the connection's `NOCOUNT` must be off (the default; it is on when the server's `user options` include 512), because the driver relies on the number of rows a statement changed to tell whether a partition exists and whether old messages are all deleted. Both are checked when the connection opens. Transactions use the default READ COMMITTED, with the database's `READ_COMMITTED_SNAPSHOT` on or off. Name columns are NVARCHAR, and the consumer group column holds 128 characters (a clustered index key is at most 900 bytes); the key, value and headers are VARBINARY(MAX), each at most 2 GiB; the records of one `Publish` are likewise split into INSERT statements of about 1 MiB.

**Oracle**: blank-import mdb's oracle driver (app bundles only mysql); Oracle 12.2 or later is required. mdb's oracle driver is built on godror, which needs cgo and Oracle Instant Client on the machine that runs it. In mdb an Oracle database is a schema, and the queue's tables live in the connection's current schema: the login user's own schema, or the `CURRENT_SCHEMA` set by the DSN's `alterSession`:

```go
import _ "github.com/qq1060656096/drugox/mdb/oracle"
```

```yaml
database:
  queue:
    default:
      driver: oracle
      dsn: user="app" password="secret" connectString="127.0.0.1:1521/FREEPDB1"
```

The session's `COMMIT_WAIT` must not be `NOWAIT`, or a database crash may lose messages whose `Publish` already returned nil. It is checked in `V$PARAMETER` when the connection opens, and not checked when the account may not query that view (ordinary application accounts may not). Transactions use the default READ COMMITTED. There is no `ON CONFLICT`, so inserts and upserts use MERGE inside a PL/SQL block: when two connections insert the same primary key at once, the later one gets `ORA-00001`, and the block runs the MERGE again instead of returning the error. Table and column names are unquoted, so Oracle stores them in upper case; the key, value and headers are BLOBs. Oracle stores zero-length values as NULL, so a message with an empty value (`[]byte{}`) is read back with no value (nil); the records of one `Publish` are likewise split into INSERT statements (`INSERT ALL`) of about 1 MiB.

**Tables**: the tables are created by the project's migrations. Add a migration with module `mqueue` to the queue's database group, put in it the SQL returned by `database.Schema("mysql")` (or `"sqlite"`, `"postgres"`, `"sqlserver"`, `"oracle"`), that is, `mqueue/database/schema/<database>.sql`, and run it with `migrate up`:

```bash
drugox migrate new mqueue create_mqueue_tables --group queue --driver mysql
```

Once the tables exist, create topics with `Manager.CreateTopics` (`queue topic create`). If the tables are missing, an error says to add the migration first.

| Table | Content |
| --- | --- |
| `mqueue_partitions` | One row per partition of each topic; `next_seq` is the sequence number of the next record |
| `mqueue_records` | Records, numbered consecutively from 0 within a partition |
| `mqueue_offsets` | Positions committed by consumer groups |
| `mqueue_members` | Consumer group members, renewed by heartbeat |
| `mqueue_claims` | Partition locks: within a consumer group, one partition is held by one member at a time |

**How it works**:

- Publishing: each `Publish` is one transaction that takes a consecutive range of sequence numbers per partition and inserts the records; if a partition does not exist, the whole transaction rolls back. On success the returned positions are the sequence numbers.
- Consumer groups: each consumer instance is a member renewed by heartbeat. All members compute the assignment with the same rule (Kafka's RoundRobinAssignor), so no leader is needed. Partition locks ensure a partition is processed by one instance at a time, and committing a position checks that the lock is still held.
- Rebalancing: after instances join or leave, reassignment finishes within one or two heartbeat intervals. When a process dies outright, its partitions are taken over only after their locks expire (`session_timeout`).
- Clock: member and lock expiry times use the database's clock. SQLite uses the local clock directly; on the other databases the machines' clocks may differ, so the driver reads the database time every 30 seconds and keeps its difference from the local clock.
- Reading: messages published by the same process wake readers immediately; messages from other processes are seen within `poll_interval`.
- Retention: while consumers are running, messages older than `retention` are deleted every `cleanup_interval`, from the front of the partition, whether or not they were consumed, as in Kafka.

## The kafka driver

`mqueue/kafka` connects to Kafka (3.x and later) with [franz-go](https://github.com/twmb/franz-go). Positions are Kafka offsets and consumers are Kafka consumer groups, so Kafka's own tools (such as `kafka-consumer-groups.sh`) can inspect them. app bundles only the database driver, so a project on Kafka blank-imports this package:

```go
import _ "github.com/qq1060656096/drugox/mqueue/kafka"
```

```yaml
queue:
  connections:
    default:
      driver: kafka
      brokers: [127.0.0.1:9092]  # broker addresses, required; also a comma-separated string, such as ${KAFKA_BROKERS}
      client_id: drugox          # client ID sent to the brokers, default drugox
      username: app              # SASL username; no authentication when empty
      password: ${KAFKA_PASSWORD}
      sasl_mechanism: plain      # plain (default), scram-sha-256 or scram-sha-512
      tls: true                  # connect with TLS, verified against the system roots, default false
      create_topics: false       # when true, queue topic create creates topics, for tests and local development, default false
```

PLAIN sends the password to the broker as is, so use it together with `tls`.

**Topics**: ops create them, with the partition count in the config, which is checked when consumers start; retention and replication come from the topic's own config, and `retention` in the config is not used. When `create_topics` is true, `queue topic create` creates the missing topics with the configured partition count and the broker's default replication and retention; when it is false (the default), it returns `ErrUnsupported`, and the `queue topic create` command skips such a connection and only checks its topics; see [app](../app/README.en.md#queue-commands).

**How it works**:

- Publishing: a connection shares one producer. `mqueue` picks the partition, writes are idempotent, and `Publish` returns once all in-sync replicas have acknowledged (`acks=all`). When one `Publish` of several messages fails, some may have been written. Positions are offsets in decimal, and times are truncated to milliseconds. A single message is limited by the broker's `message.max.bytes` (about 1 MiB by default).
- Consumer groups: each consumer instance is a member of a Kafka consumer group, using the classic protocol with franz-go's default cooperative-sticky assignment and no auto-commit. `session_timeout` maps to `session.timeout.ms` and must be within the range the broker allows (6 seconds to 30 minutes by default), or starting fails.
- Rebalancing: rebalances are allowed only after polled messages have been handed to their partitions. When a partition is revoked, processing stops, the message being handled finishes and is committed, and only then is the partition handed over, so `handle_timeout` must be shorter than the rebalance timeout (60 seconds).
- Reading: when 100 messages read from a partition are waiting to be processed, fetching that partition pauses, and it resumes at 50, so a partition waiting out a retry delay does not pull all its messages into memory.
- Dead letters: inspecting dead letters does not join a consumer group and uses a temporary client that reads only that partition; skipping and replaying move the cursor through the admin API, which the broker refuses while the group has running members.

## Mapping to Drupal

| Drupal | mqueue |
| --- | --- |
| `\Drupal::queue('name')` | `Manager.Topic("name")` |
| `QueueInterface::createItem($data)`, returning the item ID | `Topic.Publish`, `Topic.PublishJSON`, returning the partition and position (`PublishResult`) |
| A `@QueueWorker` plugin | `Consumer` |
| `QueueWorkerInterface::processItem($data)` | `Handler` |
| `claimItem`, `deleteItem`, `releaseItem` | Automatic: the position is committed after successful processing |
| `RequeueException` | The handler returns an error and is retried in place |
| `DelayedRequeueException` | Retry topics (`delay` in `retry`) |
| `SuspendQueueException` | Not provided; return an error when a downstream is unavailable and rely on retries and the dead letter topic |
| Processing queues on cron (`cron` on `@QueueWorker`) | A long-running process runs `Run` (the `queue consumer run` command) |
| `drush queue:run` | `queue consumer run` |
| `drush queue:list` | `queue topic list`, `queue consumer lag` |
| `DatabaseQueue` (the `queue` table) | The `database` driver |

In Drupal a queue has a single worker and an item is deleted once processed; here a topic can have several consumers, each getting its own copy, and messages are kept according to `retention`.

## Not provided

| Thing | Notes |
| --- | --- |
| Deduplication | Duplicates from publishing and processing are the business's job; handlers must be idempotent |
| Creating topics automatically | Ops create Kafka topics (tests can turn on `create_topics`); databases use `queue topic create` |
| Topic prefixes | The name in the config is the actual name; use different connections or databases per environment |
| Delayed business messages | Only retry topics have a delay |
| Priorities | Use separate topics and consumers per priority |
| Transactions, exactly-once | At-least-once plus idempotency |
| Ordering across partitions | Order is guaranteed only within a key (a partition) |
| Deleting dead letters by hand | Dead letters are deleted only by retention; `skip` only moves the cursor |

## Errors

| Error | When |
| --- | --- |
| `ErrUnknownDriver` | The driver in the config is not registered |
| `ErrInvalidConsumer` | A consumer definition is invalid or does not match the config |
| `ErrTopicNotFound` | The topic is not declared in the config |
| `ErrReservedTopic` | Publishing to a retry or dead letter topic |
| `ErrConsumerNotFound` | No consumer is registered with this name |
| `ErrNoDeadLetterTopic` | Showing or handling dead letters of a consumer without a dead letter topic |
| `ErrDeadLetterNotFound` | The partition of the dead letter topic has no dead letter at this position |
| `ErrConnNotFound` | The connection does not exist, or no topic uses it |
| `ErrTopicMismatch` | The topic does not exist in the backend, or its partition count differs from the config |
| `ErrMessageTooLarge` | A message exceeds `MaxMessageBytes` |
| `ErrReservedHeader` | A message header starts with `mqueue.` or is `x-tenant-id` |
| `ErrUnsupported` | The driver does not support the operation, such as creating topics in the Kafka driver without `create_topics` |

Config errors (`Config.Validate`) are all returned at once, each with its config path, such as `queue.consumers.order_send_email.dead_letter_topic: required`.

## API overview

| Name | Description |
| --- | --- |
| `New(cfg, env, consumers, opts...)` | Validates the config and consumers, creates connections |
| `(*Manager) Topic(name)`, `MustTopic(name)` | Gets a topic to publish to |
| `(*Manager) Run(ctx, names...)` | Runs consumers, all of them when `names` is empty |
| `(*Manager) CheckTopics(ctx, names...)` | Checks that topics exist and partition counts match |
| `(*Manager) Topics(ctx)`, `CreateTopics(ctx)` | Lists and creates topics |
| `(*Manager) Lag(ctx, consumer)` | A consumer's lag on each partition |
| `(*Manager) DeadLetterLag(ctx, consumer)`, `DeadLetters(ctx, consumer, filter)`, `DeadLetter(ctx, consumer, partition, position)` | Pending dead letter counts, the pending dead letters, one dead letter by position |
| `(*Manager) ReplayDeadLetters(ctx, consumer, filter)`, `SkipDeadLetters(ctx, consumer, filter)` | Replays or skips pending dead letters |
| `(*Manager) Consumers()`, `ConsumerTopics(name)`, `ConsumerInfos()` | Consumer names, the topics a consumer uses, and each consumer's connection and topics by kind |
| `(*Manager) Conn(name)` | Gets a connection directly, for command-line tools |
| `(*Manager) Close()` | Closes all connections |
| `(*Topic) Publish(ctx, msgs...)`, `PublishJSON(ctx, key, v)` | Publishes synchronously and returns each message's partition and position (`PublishResult`) |
| `Permanent(err)`, `IsPermanent(err)` | Marks and detects errors not worth retrying |
| `Register(name, factory)`, `Drivers()`, `DecodeOptions` | Driver registration and option decoding |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mqueue
```

## Tests

```bash
go test ./mqueue/...
```

The `mqueue/database` tests run the same conformance suite, and also test taking over a partition after its lock expires, refusing to commit after the lock is taken, rejoining after a member is judged expired, deleting by retention, and two connection pools reading and writing the same database. By default they run only on SQLite, a local file that needs no external service. With `-tags integration` and `DRUGOX_TEST_MYSQL_DSN` set, they run again on MySQL, each test in a temporary database, along with tests that a non-strict `sql_mode` is rejected, that a message that is too long is refused, and that the database's clock is used. With `DRUGOX_TEST_POSTGRES_DSN` set, they run again on PostgreSQL, each test in a temporary schema, along with tests that `synchronous_commit` set to `off` is rejected, that publishing from several connections to one partition still succeeds when the server defaults to REPEATABLE READ, and that the database's clock is used. With `DRUGOX_TEST_SQLSERVER_DSN` set, they run again on SQL Server, each test in a temporary database, along with tests that `DELAYED_DURABILITY` set to `FORCED` and `NOCOUNT` turned on are rejected, that several connections creating the same topic, committing the same position and publishing to one partition at once neither deadlock nor hit a primary key violation (with `READ_COMMITTED_SNAPSHOT` both on and off), that a connection is still usable after a publishing transaction is canceled, and that the database's clock is used. With `DRUGOX_TEST_ORACLE_DSN` set, they run again on Oracle, each test in a temporary schema (a user that cannot log in), along with tests that `COMMIT_WAIT` set to `NOWAIT` is rejected, that an ordinary application account that cannot query `V$PARAMETER` still publishes and consumes, that keys and values over 32 KiB work, that several connections creating the same topic, committing the same position and publishing to one partition at once hit no primary key violation, and that the database's clock is used. The DSN's account must be able to create and drop users; godror must find Instant Client, so add `libDir` to the DSN when it is not in a default location. Oracle Free defaults `processes` to 200, and when the parallel conformance tests open many connections at once the listener reports `ORA-12516`, so raise it on the test database first (`ALTER SYSTEM SET processes=1000 SCOPE=SPFILE`, then restart). On macOS (ARM64), Instant Client 23.3 crashes as soon as it connects; use 23.26 or later:

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/' go test -tags integration ./mqueue/database/
DRUGOX_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable' go test -tags integration ./mqueue/database/
DRUGOX_TEST_SQLSERVER_DSN='sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable' go test -tags integration ./mqueue/database/
DRUGOX_TEST_ORACLE_DSN='user="system" password="secret" connectString="127.0.0.1:1521/FREEPDB1"' go test -tags integration ./mqueue/database/
```

The `mqueue/kafka` tests run the same conformance suite, and also test the connection options, not creating topics by default, looking up topics without cached metadata (partitions added elsewhere show up at once), SASL authentication, pausing and resuming fetches without losing or repeating messages, reading and lag after earlier messages are deleted, and stopping on errors that cannot be retried and on handler errors. By default they run on franz-go's in-process Kafka (kfake), one per test, with no external service. With `-tags integration` and `DRUGOX_TEST_KAFKA_BROKERS` set, the conformance suite and the topic lookup test run again on a real Kafka, and the topics and consumer groups the run created are deleted afterwards:

```bash
DRUGOX_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test -tags integration ./mqueue/kafka/
```

`mqueue_test` runs the conformance suite on the test driver `memory` (`internal/mqueuetest`) to verify partitioning, commits, retries, dead letters, stopping and the rest of the processing logic; `run_test.go` uses a driver that fails on demand to test write failures, panics and timeouts. `Example` has `// Output:` and runs as a test.
