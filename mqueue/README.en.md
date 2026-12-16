# mqueue

[简体中文](README.md) | English

Package `mqueue` is a message queue whose concepts, config names and processing model all match Kafka: business code only says what to send and how to handle it. The backend is Kafka or a database; both share the same code, and switching backends only changes the config.

```go
import "github.com/qq1060656096/drugox/mqueue"
```

Drivers are registered the way `database/sql` does it: this package imports no driver, the application blank-imports the ones it needs. drugox applications (package `app`) already blank-import both built-in drivers:

- [`mqueue/kafka`](kafka/doc.go): Kafka, connected with franz-go.
- [`mqueue/database`](database/doc.go): messages are stored in a database of the `database` section; SQLite, MySQL, PostgreSQL, SQL Server and Oracle are supported.

## Features

- **Same as Kafka**: topics, partitions, offsets, consumer groups, `auto_offset_reset` and `session_timeout` are Kafka's concepts and config names. On a Kafka connection a consumer group is a Kafka consumer group, and Kafka's own tools show the same lag as `queue consumer lag`.
- **Switch backends in the config only**: retries, dead letters, headers, tenants and validation are done once; backends only read and write, partition and run consumer groups, and both pass the same conformance tests.
- **Complete config**: every key is required, there are no defaults. Mistakes, unknown keys and missing keys all fail at startup, every error is reported at once and names its key.
- **Code only gives names**: producers are looked up by name, consumers only give a `group_id` and a handler; which topics are subscribed to and what happens on failure are in the config, and operations create topics and groups from it.
- **At least once**: one message at a time, in order within a partition, the offset is committed after the message is handled. Failures are retried in place; once the attempts are used up the message goes to the dead letter topic or is dropped.
- **Dead letters can be inspected and replayed**: every consumer group has its own dead letter topic and dead letter group, and `queue dead-letter` shows, replays and skips them.

## Quick start

Config (the `queue` section of `config/config.yaml`):

```yaml
queue:
  - name: main                              # connection name: named by purpose, used in code, on the command line and in logs
    connection:                             # the backend and its own options, the only block that changes when switching backends
      driver: kafka
      bootstrap_servers: "${KAFKA_BOOTSTRAP_SERVERS}"
      client_id: shop
      security_protocol: SASL_SSL
      sasl_mechanism: SCRAM-SHA-256
      sasl_username: "${KAFKA_USERNAME}"
      sasl_password: "${KAFKA_PASSWORD}"
    topics:                                 # every topic the program reads or writes on this connection, dead letter topics included
      - name: order.created
        partitions: 6
        retention: 168h
      - name: order.inventory.dlq
        partitions: 3
        retention: 720h
    producers:
      - name: order
        delivery_timeout: 120s
        acks: all
        enable_idempotence: true
        compression_type: zstd
    consumers:
      - group_id: order.inventory
        topics:
          - order.created
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 5
        backoff: 1s
        on_exhausted: dead_letter
        dead_letter_topic: order.inventory.dlq
        dead_letter_group_id: order.inventory.dead-letter
```

Code (in a module):

```go
func Module() app.Module {
	return app.Module{
		Name: "order",
		Boot: func(_ context.Context, a *app.App) error {
			q := a.Queue.MustConnection("main") // always get the connection first
			orders = q.MustProducer("order")
			return nil
		},
		Consumers: func(*app.App) []app.Consumer {
			return []app.Consumer{{Connection: "main", GroupID: "order.inventory", Handler: reserveStock}}
		},
	}
}

// sending: synchronous, returns the partition and offset of every message
res, err := orders.Send(ctx, "order.created", mqueue.Message{Key: "A1001", Value: b})

// handling: returning an error retries in place; return Permanent when retrying cannot help
func reserveStock(ctx context.Context, m mqueue.TopicMessage) error {
	var o OrderCreated
	if err := json.Unmarshal(m.Value, &o); err != nil {
		return mqueue.Permanent(err)
	}
	return stock.Reserve(ctx, o.OrderID) // must be safe to run more than once
}
```

Deployment:

```bash
app migrate up                  # database connections need their tables first
app queue topic create --all    # create the topics that do not exist yet, existing ones are left alone
app queue consumer create --all # set the start offsets of consumer groups, existing ones are left alone
app serve                       # the HTTP service, only sends
app queue consumer run --all    # consumers run in their own process
```

Without `app`, decode the config yourself and call `mqueue.New(cfg, env)`, call `CheckConsumers` after registering consumers, then run them with `Run`. [database/example_test.go](database/example_test.go) is a complete program that uses only the public API: it reads the config with `mconfig`, opens a SQLite file database with `mdb`, passes `mdb.Manager.Conn` to mqueue as `Env.DB`, creates the queue tables with `database.Schema`, then creates the topics and the consumer group, sends a message and handles it.

## Objects

There are only three objects and two kinds of message:

| Object | How to get it | Description |
| --- | --- | --- |
| `Connection` | `Manager.MustConnection(name)` | An entry of the `queue` section, one backend. It is the entry point: code always gets the connection first |
| `Producer` | `Connection.MustProducer(name)` | A set of send options from the config, not bound to a topic, sends `Message` |
| `Consumer` | `Connection.MustConsumer(groupID, handler)` | Registers a handler for a consumer group of the config, receives `TopicMessage` |

- `Message` is `Key`, `Value` and `Headers`.
- `TopicMessage` is `Message` plus `Topic`, `Partition`, `Offset`, `Time` and `Attempt` (which attempt this is, from 1).

A topic is not an object, only a name in the connection's config and what is required of it. `MustX` panics on errors and is only for wiring at startup; `X` returns the error.

## Config

The `queue` section is a list of connections. Every key is required, there are no defaults; `topics`, `producers` and `consumers` that are not used can be left out entirely. Names (`name`, `group_id`) are the real names in the backend. They cannot contain whitespace or control characters; other limits are the backend's.

### Connections

| Key | Description |
| --- | --- |
| `name` | Connection name, unique in the `queue` section. Name it by purpose (`main`, `events`), it does not change when switching backends |
| `connection.driver` | `kafka` or `database` |
| other keys of `connection` | The backend's own options, see [Kafka](kafka/doc.go) and [database](database/doc.go) |

Kafka: `bootstrap_servers`, `client_id`, `security_protocol`; protocols starting with `SASL_` also need `sasl_mechanism`, `sasl_username` and `sasl_password`; `ssl_ca_location` is optional.

Database: `database_group` and `database_connection` refer to a database of the `database` section, `poll_interval` is how often to look for new messages.

### topics

| Key | Description |
| --- | --- |
| `name` | Topic name, unique in the connection |
| `partitions` | Number of partitions, at least 1 |
| `retention` | How long messages are kept, not negative, `0` keeps them forever |

`partitions` and `retention` are what the application requires of the topic: `queue topic create` creates it with them, and `queue topic list` compares them with the actual values in the backend. Different actual values do not affect startup, sending or consuming; only a missing topic is an error.

### producers

| Key | Description |
| --- | --- |
| `name` | Producer name, unique in the connection |
| `delivery_timeout` | How long one send can take at most, more than 0 |
| `acks`, `enable_idempotence`, `compression_type` | Kafka connections only, required there; not allowed on database connections |

### consumers

| Key | Description |
| --- | --- |
| `group_id` | Consumer group ID, unique in the connection. Used to register the consumer in code and on the command line |
| `topics` | Topics subscribed to: at least one, no duplicates, all declared on this connection, not a dead letter topic |
| `auto_offset_reset` | Where to start reading a partition that has no offset yet: `earliest` or `latest` |
| `session_timeout` | How long after a process dies its partitions go to other processes, more than 0 |
| `auto_commit_interval` | How often to commit the offsets handled so far, `0` commits after every message |
| `handle_timeout` | Timeout for handling one message, more than 0 |
| `attempts` | How many times a message is handled in all, at least 1 |
| `backoff` | Wait between two attempts, doubled each time, at most 1 hour |
| `on_exhausted` | What to do once the attempts are used up: `dead_letter` or `drop` |
| `dead_letter_topic` | Dead letter topic, required with `dead_letter`, not allowed with `drop`. Belongs to this group only |
| `dead_letter_group_id` | Dead letter group, same conditions. Belongs to this group only and cannot be another `group_id` |

The consumer groups in the config and the consumers registered in code must match one to one: a `group_id` missing from the config fails at the registering call (`Connection.Consumer`), and a group in the config without a registered consumer is reported by `CheckConsumers`. With `app`, it registers the consumers modules return and calls `CheckConsumers`, and `New` reports all the errors at once.

### Validation

`Config.Validate` (called by `app` when loading the config) checks the config itself without connecting to the backend. All errors are reported at once, each with its config path, using names where there are names and indexes where there are not:

```text
queue[main].consumers[order.inventory].backoff: required
queue[main].producers[order].acks: not supported by driver database
queue[main].topics[2].name: required
queue[main].consumers[order.inventory].topics[0]: topic "order.paid" is not declared in queue[main].topics
```

Nothing connects to the backend at startup; a database connection that refers to a database that does not exist fails in `New`.

## Sending

```go
res, err := q.MustProducer("order").Send(ctx, "order.created", msgs...)
```

- Sending is synchronous: when it returns `nil` the messages are written as the producer's options require. One call can send several messages, all to the same topic, and returns the `Partition` and `Offset` (`int64`) of each.
- Messages with the same key go to the same partition (Kafka's default murmur2, see `KeyPartition`) and are handled in the order they were sent; messages without a key are spread by the backend.
- Messages are checked before anything is sent, and if any check fails none is sent: the topic is not declared on this connection or is a dead letter topic (`ErrTopicNotAllowed`), a header of mqueue's own is used (`ErrReservedHeader`), or a message is larger than 1000 KiB (`ErrMessageTooLarge`, key, value and headers together).
- If the topic does not exist in the backend, `ErrTopicNotFound` is returned; it is not created.
- A send waits at most `delivery_timeout`. After a timeout or error it is unknown whether the messages were written, and mqueue does not resend: losing nothing between writing to the database and sending is up to the business's local outbox table, and duplicates are up to the handler.

## Consuming

```go
q.MustConsumer("order.inventory", reserveStock)
```

- Consumers are run by `Manager.Run` (`queue consumer run`), in a process of their own, not in `serve`. Every process that runs adds a member to the consumer group, and partitions are shared among the members.
- Before starting, the subscribed topics and the dead letter topic are checked to exist; if one is missing no consumer runs.
- One message at a time, in order within a partition, different partitions at the same time. Handled offsets are committed every `auto_commit_interval` and once more when stopping. Delivery is at least once, and handlers must be safe to run more than once.
- The handler's ctx carries the `handle_timeout` deadline, the tenant ID given when sending and the log fields, and is not canceled when consuming stops. mqueue always waits for the handler to return and never interrupts it, so handlers must respect the deadline.
- When stopping (ctx done), no new messages are taken and the message being handled waits for its handler: if it succeeds it is committed; if it fails it is not retried, not sent to the dead letter topic and not committed, and is handled again from the start next time.

## Failure handling

| Handler | Result |
| --- | --- |
| returns `nil` | success |
| returns an error, panics | retried in place, `attempts` times in all, waiting from `backoff` and doubling each time, at most 1 hour |
| returns `mqueue.Permanent(err)` | not retried |

Once the attempts are used up (or on `Permanent`), `on_exhausted` decides:

- `dead_letter`: written to the dead letter topic, always waiting for every replica. If it cannot be written it is retried forever, and the original message is not committed until it is, so the partition waits on it.
- `drop`: an error log (`message dropped`) is written and the message is dropped.

mqueue has no retry topics and no delayed messages. To "try again a while later", raise `attempts` and `backoff`, or let the message go to the dead letter topic and `replay` it by hand.

## Dead letters

Every `dead_letter` consumer group has its own dead letter topic and dead letter group. The offset the dead letter group commits on the dead letter topic is a cursor: dead letters before it are done, the ones after it are pending. Dead letters carry these headers:

| Header | Content |
| --- | --- |
| `mqueue.topic` | The topic the message was first sent to |
| `mqueue.partition` | Its original partition |
| `mqueue.offset` | Its original offset in the partition |
| `mqueue.time` | When it was first written |
| `mqueue.group_id` | The consumer group that failed to handle it |
| `mqueue.attempts` | How many times it was handled before going to the dead letter topic |
| `mqueue.error` | The last error, at most 1024 bytes |
| `x-tenant-id` | The tenant when it was sent, only if there was one |

| Command | Method | What it does |
| --- | --- | --- |
| `queue dead-letter list` | `DeadLetterPending` | Pending dead letters and the time of the oldest one, per partition |
| `queue dead-letter show` | `DeadLetters`, `DeadLetter` | Shows pending dead letters, or one by partition and offset (done ones too) |
| `queue dead-letter replay` | `ReplayDeadLetters` | Hands the dead letters in order to the group's handler, moving the cursor past each one that succeeds; stops at the first failure |
| `queue dead-letter skip` | `SkipDeadLetters` | Only moves the cursor past them, without handling them |

`replay` calls the handler directly in the command's own process and writes to no topic: other consumer groups subscribed to the same topic do not receive the message again. The handler sees the original message's `Topic`, `Partition`, `Offset` and `Time`, and `Attempt` is the dead letter's attempts plus 1. `replay` and `skip` require `--all` or `--limit n`, and `--partition` limits them to some partitions.

The same message can be in the dead letter topic twice (the process exited after writing the dead letter and before committing): dead letters with the same `mqueue.topic`, `mqueue.partition` and `mqueue.offset` are the same message.

Kafka keeps the offsets of a consumer group without members only for `offsets.retention.minutes` (7 days by default). Set it to no less than the retention of the dead letter topics, or the cursor is cleared and done dead letters show up as pending again.

## Command line

The commands are in `app`; every application that uses mqueue has them:

| Command | What it does |
| --- | --- |
| `queue topic list` | Lists the declared topics: configured partitions and retention, the actual values in the backend, and a status of `ok`, `missing`, `partitions_mismatch` or `retention_mismatch`. Exits non-zero only on `missing` |
| `queue topic create` | Creates the topics that do not exist yet, existing ones are left alone; undeclared ones are created with `--partitions` and `--retention`, and `--save-config` adds them to the config file |
| `queue consumer list` | Lists consumer groups, their topics, `on_exhausted`, dead letter topic and dead letter group. Together with `topic list` this is everything operations has to create |
| `queue consumer create` | Sets the start offsets of consumer groups and their dead letter groups, existing ones are left alone; groups not in the config are created with `--topic` and `--auto-offset-reset` |
| `queue consumer lag` | Committed offsets and lag per partition |
| `queue consumer run` | Runs consumers |
| `queue dead-letter list/show/replay/skip` | See [Dead letters](#dead-letters) |

- Commands that change things or run consumers (`topic create`, `consumer create`, `consumer run`) require names or `--all`; read-only commands list everything when no name is given.
- When a name exists on several connections, pick one with `--connection`.
- `topic create` and `consumer create` with `--dry-run` change nothing and only print the SQL to run on database connections, for a DBA to run; Kafka connections are skipped.
- Table headers and cells and the fields of `dead-letter show` are not translated, empty cells are `-`, so scripts can split columns on whitespace.

## Tenants and logs

The tenant ID in the ctx when sending (`mtenant.WithID`) is written to the `x-tenant-id` header and put back into the handler's ctx. The handler's ctx carries the log fields `group_id`, `topic`, `partition`, `offset` and `attempt`, plus `x-tenant-id` when there is a tenant, and every log written with that ctx has them.

The log messages written by mqueue are fixed and can be used for alerts (in `app` they go to the `queue` channel):

| Message | Level | When |
| --- | --- | --- |
| `consumer started`, `consumer stopped` | info | A member of a consumer group starts or stops |
| `consumer failed` | error | The backend refused (for example no permission); every consumer stops |
| `message handling failed` | warn | A handler failed once, with `attempt` and `error` |
| `handler panicked` | error | A handler panicked, with the stack |
| `handler still running after handle_timeout` | error | A handler has not returned after `handle_timeout` |
| `message moved to dead letter topic` | error | A message went to the dead letter topic, with `dead_letter_topic`, `dead_letter_partition` and `dead_letter_offset` |
| `message dropped` | error | `drop` dropped a message |
| `write dead letter failed, retrying` | error | Writing a dead letter failed and is retried |
| `commit failed` | warn | Committing offsets failed and is retried |
| `dead letters replayed`, `dead letters skipped` | info | How many dead letters `replay` or `skip` handled |
| `dead letter replay stopped` | error | `replay` stopped at a failing dead letter |

## Drivers

A backend implements `Driver`, `Conn` and `Claim` (and `SQLPrinter` when it uses SQL) and registers with `Register` in `init()`. Drivers only read and write, partition and run consumer groups; their own options are decoded with `DecodeOptions`, and unknown keys are reported as `not supported by driver <name>`. New drivers are verified with the conformance tests of `internal/mqueuetest` (`mqueuetest.Run`).

| | Kafka | Database |
| --- | --- | --- |
| Consumer groups | Kafka consumer groups | Members are kept in tables with Kafka's rules: sticky assignment, membership changes handled within a second, partitions released after the rebalance timeout |
| New messages are read | at once | at once when sent by the same process, at most `poll_interval` later otherwise |
| Retention | Kafka deletes by `retention.ms` | Running consumers delete by the config once a minute; nothing is deleted while no consumer runs |
| `--dry-run` | skipped | prints the SQL to create topics and set start offsets |
| Tables | not needed | migrations, see [database](database/doc.go) |

## Not done

Asynchronous sending, transactions and exactly once, retry topics, delayed messages, batch handling, metrics and client certificates are not done.

## Errors

| Error | When |
| --- | --- |
| `ErrUnknownDriver` | The `driver` in the config is not registered |
| `ErrConnectionNotFound`, `ErrProducerNotFound`, `ErrGroupNotFound` | The connection, producer or consumer group looked up by name is not in the config |
| `ErrInvalidConsumer` | The handler is nil, a group is registered twice, or a group in the config has no registered consumer |
| `ErrTopicNotAllowed` | Sending to an undeclared topic or a dead letter topic |
| `ErrTopicNotFound` | The topic does not exist in the backend |
| `ErrMessageTooLarge`, `ErrReservedHeader` | A message is larger than 1000 KiB, or uses a header of mqueue's own |
| `ErrNoDeadLetter` | Looking at or handling dead letters of a `drop` group |
| `ErrDeadLetterNotFound` | There is no dead letter at that offset of the dead letter topic |
| `*DeadLetterError` | `ReplayDeadLetters` stopped at a failing dead letter, with its partition, offset and the handler's error |
| `ErrUnsupported` | The backend does not support the operation, such as printing SQL on a Kafka connection |

## API overview

| Name | Description |
| --- | --- |
| `New(cfg, env, opts...)` | Validates the config and creates the connections, without connecting |
| `Manager.Connection`, `MustConnection`, `Connections` | Get connections |
| `Manager.CheckConsumers` | Checks the consumer groups of the config against the registered consumers |
| `Manager.Run(ctx, consumers...)` | Runs consumers, all of them when none are given |
| `Manager.Close` | Closes every connection |
| `Connection.Producer`, `MustProducer` | Get producers |
| `Connection.Consumer`, `MustConsumer` | Register consumers |
| `Connection.Topics`, `CreateTopic`, `CreateTopicSQL` | Look at and create declared topics |
| `Connection.CheckTopicSpec`, `CreateTopicSpec`, `CreateTopicSpecSQL` | Check and create topics that are not declared yet |
| `Connection.Groups`, `CreateGroup`, `CreateGroupSQL`, `Lag` | Look at consumer groups, set their start offsets, look at their lag |
| `Connection.CheckGroupSpec`, `CreateGroupSpec`, `CreateGroupSpecSQL` | Check and create consumer groups that are not in the config (`GroupSpec`) |
| `Connection.DeadLetterPending`, `DeadLetters`, `DeadLetter`, `ReplayDeadLetters`, `SkipDeadLetters` | Dead letters |
| `Producer.Send(ctx, topic, msgs...)` | Synchronous sending |
| `Permanent(err)`, `IsPermanent(err)` | Errors that are not retried |
| `KeyPartition(key, n)` | The partition of a key, for drivers |
| `Register`, `Drivers`, `DecodeOptions` | Drivers |

## Tests

```bash
go test ./mqueue/... ./internal/mqueuetest/...
```

The core's tests use `memory`, an in-process driver of `internal/mqueuetest` that is only for tests. The Kafka driver runs the conformance tests on franz-go's kfake by default; the database driver runs them on SQLite by default. Integration tests against a real Kafka and other databases use the environment variables of `internal/testutil`:

```bash
DRUGOX_TEST_KAFKA_BROKERS=127.0.0.1:9092 go test -tags integration ./mqueue/kafka/...
```
