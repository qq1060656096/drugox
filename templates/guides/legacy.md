本项目演示给老系统补一个消费者（接入老系统）：老借阅系统已经把每次还书写进自己的 Kafka，积分接口也早就有了，
缺的只是从 Kafka 到接口的这一段。消费组 `loanpoints.award` 逐条读 topic `legacy_returns`，调用积分接口给读者加 10 分；
接口拒绝的、内容不对的消息进死信 `loanpoints.award.dlq`，接口故障时原地重试。老系统的代码一行都不用改。

代码在 `internal/module/loanpoints`（消费消息、调用接口）和 `internal/module/legacy`（模拟的老系统接口，数据在内存里，重启后清空）；
topic 和消费组在 `config/config.yaml` 的 `queue` 段，接口地址在 `loanpoints` 段。

这里的 Kafka 是 `make up` 启动的，topic `legacy_returns` 由 `make init` 建出来，代替老系统已有的那个。
`make run` 相当于老系统，在另一个终端运行 `make consumer`，它是补上的那一段。
8080 端口被占用时，在 `.env` 里把 `HTTP_ADDR` 和 `POINTS_API_URL` 一起改掉。

像老系统那样直接往 Kafka 写三条消息，第二条是重复的，第三条的读者没有登记：

```bash
docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
  --bootstrap-server localhost:9092 --topic legacy_returns <<'JSON'
{"loan_id":"L-1001","reader":"R-1","isbn":"9780132350884"}
{"loan_id":"L-1001","reader":"R-1","isbn":"9780132350884"}
{"loan_id":"L-1002","reader":"R-9","isbn":"9780134190440"}
JSON
curl -s localhost:8080/legacy/readers         # R-1 有 10 分：重复的消息没有多加
go run ./cmd/app queue consumer lag           # LAG 都是 0：进了死信的第三条也算处理完了
go run ./cmd/app queue dead-letter show loanpoints.award
#   mqueue.error:     loanpoints: rejected by the points api: status 422: {"code":1002,"msg":"reader not found: R-9"}
#   value:            {"loan_id":"L-1002","reader":"R-9","isbn":"9780134190440"}
```

在老系统里登记这位读者，再重放死信：

```bash
curl -s -X PUT localhost:8080/legacy/readers/R-9
go run ./cmd/app queue dead-letter replay loanpoints.award --all
curl -s localhost:8080/legacy/readers         # R-9 也有 10 分了
```

最后让老系统停机：在 `make run` 的终端按 Ctrl+C，再写一条消息：

```bash
echo '{"loan_id":"L-1003","reader":"R-2","isbn":"9780134494166"}' |
  docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server localhost:9092 --topic legacy_returns
```

`make consumer` 的终端里每隔 1、2、4、8……秒出现一次 `message handling failed`。重新运行 `make run`，下一次重试就成功，
`curl -s localhost:8080/legacy/readers` 里 R-2 有 10 分，消息没有丢，也没有进死信。停机超过约 8 分半
（`attempts: 10`、`backoff: 1s`）时才进死信，恢复后用上面的 `replay` 重放。

接真实的老系统时：

1. 删掉 `internal/module/legacy` 和 `cmd/app/main.go` 里的 `legacy.Module()`，以及它的 import。
2. `.env` 里把 `KAFKA_BOOTSTRAP_SERVERS` 改成已有的 Kafka，`POINTS_API_URL`、`POINTS_API_TOKEN` 改成真实接口的地址和令牌；
   Kafka 要登录时改 `queue` 段的 `security_protocol`。
3. `queue` 段的 topic 改成实际的名字、分区数和保留时间；`service/point.go` 按实际的消息和接口改字段、成功的条件。
4. 用 `go run ./cmd/app queue topic list` 确认 topic 的状态不是 `missing`，
   再依次执行 `queue topic create loanpoints.award.dlq`、`queue consumer create --all`、`queue consumer run --all`。
   这时不要执行 `make init`：topic 的名字写错时，它会在已有的 Kafka 上建出一个空的 topic。
