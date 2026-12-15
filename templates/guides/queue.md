本项目演示图书批量导入（异步任务）：HTTP 一次提交一批图书，服务只把每本书作为一条消息发到 topic `book.import`，不入库；
消费组 `book.importer` 逐条校验并按 ISBN 登记，同一 ISBN 的另一种写法不改写已登记的书，无效的书进死信 `book.importer.dlq`。
代码在 `internal/module/book`（馆藏）和 `internal/module/bookimport`（导入），topic、生产者和消费组在 `config/config.yaml` 的 `queue` 段。

先只运行 `make run`，**不要**运行 `make consumer`（相当于暂停消费），提交三本书：

```bash
curl -s localhost:8080/books/import --json '[
  {"isbn":"978-0-13-235088-4","title":"Clean Code"},
  {"isbn":"9780132350884","title":"Clean Code (another title)"},
  {"isbn":"invalid","title":"Bad"}]'
# {"accepted":3}
go run ./cmd/app book list | grep total       # "total": 0：还没有入库
go run ./cmd/app queue consumer lag           # book.importer 各分区的 LAG 加起来是 3
```

在另一个终端运行 `make consumer`，处理完后：

```bash
go run ./cmd/app book list                    # "total": 1，书名是 Clean Code，第二条没有改写它
go run ./cmd/app queue consumer lag           # LAG 都是 0
go run ./cmd/app queue dead-letter list       # book.importer 有 1 条死信（PENDING 1）
go run ./cmd/app queue dead-letter show book.importer
#   mqueue.error:     bookimport: invalid book "invalid": ISBN invalid 不合法：要 13 位数字，最后一位校验码要正确；……
#   value:            {"isbn":"invalid","title":"Bad"}
```

无效的书改正后重新提交（`POST /books/import`），原来那条死信用 `go run ./cmd/app queue dead-letter skip book.importer --all` 跳过：
数据没变，重放还会失败。写库等临时故障会原地重试（`attempts`、`backoff`），次数用完后也进死信，
修好后用 `queue dead-letter replay book.importer --all` 重放；已经登记的书不会重复登记，也不会被改写。
