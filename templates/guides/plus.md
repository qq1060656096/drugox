本项目演示图书可借提醒（可靠事件）：读者订阅借完了的书，还书使可借册数从 0 变成 1 时，后台给每位订阅者发一条模拟提醒
（记进表 `notifications`、写一行日志，不真的发短信或邮件）。流程：

1. 还书的事务里把事件写进发件箱 `notice_outbox`，和还书一起提交或回滚；
2. 提交后把事件发到 topic `notice.available`；没发出去的由任务 `notice:relay` 补发；
3. 消费组 `notice.notifier` 给在等这本书的读者各发一条提醒。

每位读者对同一个事件只有一条通知：重复投递跳过已经通知的读者，部分读者失败时整条消息重试或进死信，
重试和重放死信只补发失败的读者。代码在 `internal/module/notice`，借阅在 `internal/module/lending`，
配置在 `config/config.yaml` 的 `notice` 段和 `queue` 段。

`make init` 之后准备一本只有一册的书和三位读者：

```bash
go run ./cmd/app book add --isbn 9780132350884 --title "Clean Code" --copies 1
for n in Alice Bob Carol; do go run ./cmd/app lending reader add --name $n; done   # 读者 1、2、3
```

一个终端运行 `make run`，另一个运行 `make consumer`，然后：

```bash
curl -s localhost:8080/loans --json '{"reader_id":3,"book_id":1}'           # Carol 借走唯一的一册：借阅记录 1
curl -s localhost:8080/subscriptions --json '{"reader_id":1,"book_id":1}'   # Alice 订阅，201
curl -s localhost:8080/subscriptions --json '{"reader_id":2,"book_id":1}'   # Bob 订阅；Carol 不订阅
curl -s -X POST localhost:8080/loans/1/return                               # 可借册数 0 → 1
curl -s localhost:8080/notifications
# Alice、Bob 各一条（"event_id":"return:1"），Carol 没有；消费者的日志里各有一行 book available notice sent (simulated)
```

故障演练：改 `config/config.yaml` 的 `notice` 段，改完重启 `make consumer`（`make run` 会自动重启），
然后再来一轮：Carol 借书（借阅记录依次是 2、3、4）、Alice 和 Bob 重新订阅、还书。

| 演练 | 配置 | 预期 |
| --- | --- | --- |
| 部分发送失败后补发 | `fail_reader_ids: [2]`<br>`fail_attempts: 2` | 第 1 次处理 Alice 收到、Bob 失败，消息原地重试，第 3 次给 Bob 补发。`go run ./cmd/app notice subscriptions --book 1` 里 Bob 这次订阅的 `attempts` 是 2 |
| 死信重放 | `fail_reader_ids: [2]`<br>`fail_attempts: 0` | Bob 3 次都失败，消息进死信：`go run ./cmd/app queue dead-letter list` 里 `notice.notifier` 有 1 条。把 `fail_reader_ids` 改回 `[]`，执行 `go run ./cmd/app queue dead-letter replay notice.notifier --all`，只给 Bob 补发 |
| 发件箱补发 | `publish_after_commit: false` | 还书后事件留在发件箱：`go run ./cmd/app notice outbox` 有 1 条。执行 `go run ./cmd/app job run notice:relay` 发出去，消费者随后发提醒；`notice outbox --all` 也列出已经发出的，`sent_at` 是发出的时间。上线时用定时任务定期执行它 |

每一轮之后 `curl -s 'localhost:8080/notifications?reader_id=1'` 和 `reader_id=2` 都只多一条，`reader_id=3` 始终没有。
同一条消息投递多次不重复通知在 `internal/module/notice/service` 的测试里覆盖（`make test`）。演练完把 `notice` 段改回默认值。
