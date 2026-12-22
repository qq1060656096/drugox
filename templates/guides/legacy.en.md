This project adds a consumer to a legacy system: the old lending system already writes every returned loan to its own Kafka, and
the points API has existed for years. Only the part between Kafka and the API is missing. Consumer group `loanpoints.award`
reads topic `legacy_returns` message by message and calls the points API, which gives the reader 10 points. Messages the API
rejects and malformed messages go to the dead letter topic `loanpoints.award.dlq`; while the API is down, messages are retried
in place. The old system does not change at all.

The code is in `internal/module/loanpoints` (consumes messages and calls the API) and `internal/module/legacy` (a stand-in for
the old system's API; its data is in memory and is gone after a restart). The topics and the consumer group are in the `queue`
section of `config/config.yaml`, the API address is in the `loanpoints` section.

The outputs below are in English. The generated config sets `lang.default_language: zh-CN`, so the command line gets
Chinese; set it to `en` for English.

Here Kafka is started by `make up`, and `make init` creates topic `legacy_returns` in place of the one the old system already
has. `make run` plays the old system. Run `make consumer` in another terminal: it is the missing part.
If port 8080 is taken, change both `HTTP_ADDR` and `POINTS_API_URL` in `.env`.

Write three messages straight to Kafka, as the old system does. The second is a duplicate, and the reader of the third is not
registered:

```bash
docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
  --bootstrap-server localhost:9092 --topic legacy_returns <<'JSON'
{"loan_id":"L-1001","reader":"R-1","isbn":"9780132350884"}
{"loan_id":"L-1001","reader":"R-1","isbn":"9780132350884"}
{"loan_id":"L-1002","reader":"R-9","isbn":"9780134190440"}
JSON
curl -s localhost:8080/legacy/readers         # R-1 has 10 points: the duplicate added nothing
go run ./cmd/app queue consumer lag           # every LAG is 0: the third message, now a dead letter, counts as handled
go run ./cmd/app queue dead-letter show loanpoints.award
#   mqueue.error:     loanpoints: rejected by the points api: status 422: {"code":1002,"msg":"reader not found: R-9"}
#   value:            {"loan_id":"L-1002","reader":"R-9","isbn":"9780134190440"}
```

Register the reader in the old system, then replay the dead letter:

```bash
curl -s -X PUT localhost:8080/legacy/readers/R-9
go run ./cmd/app queue dead-letter replay loanpoints.award --all
curl -s localhost:8080/legacy/readers         # R-9 has 10 points now
```

Finally take the old system down: press Ctrl+C in the terminal of `make run`, then write another message:

```bash
echo '{"loan_id":"L-1003","reader":"R-2","isbn":"9780134494166"}' |
  docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server localhost:9092 --topic legacy_returns
```

The terminal of `make consumer` prints `message handling failed` after 1, 2, 4, 8... seconds. Run `make run` again: the next
retry succeeds, and in `curl -s localhost:8080/legacy/readers` R-2 has 10 points. The message was neither lost nor moved to the
dead letter topic. That happens only when the API is down for more than about 8.5 minutes (`attempts: 10`, `backoff: 1s`);
replay the dead letters as above once it is back.

To connect a real legacy system:

1. Delete `internal/module/legacy`, and `legacy.Module()` and its import in `cmd/app/main.go`.
2. In `.env`, set `KAFKA_BOOTSTRAP_SERVERS` to the existing Kafka, and `POINTS_API_URL` and `POINTS_API_TOKEN` to the address and
   token of the real API. If Kafka requires a login, change `security_protocol` in the `queue` section.
3. In the `queue` section, set the topic to its real name, partition count and retention. In `service/point.go`, adapt the
   fields and the success condition to the real messages and API.
4. Check with `go run ./cmd/app queue topic list` that the topic is not `missing`, then run
   `queue topic create loanpoints.award.dlq`, `queue consumer create --all` and `queue consumer run --all` in turn.
   Do not run `make init` here: if the topic name is misspelled, it creates an empty topic on the existing Kafka.
