本项目演示多图书馆运营（多租户）：每个馆是一个租户，有自己的库（{{if eq .DB "sqlite"}}`runtime/tenant_a.db`、`runtime/tenant_b.db`{{else}}{{.DBName}} {{if .TenantSchemas}}schema{{else}}库{{end}} `tenant_a`、`tenant_b`{{end}}），
所以借阅规则、图书、读者、借阅记录各馆独立，ID 各自从 1 开始。缓存的 key 带馆，队列消息带 `x-tenant-id`，
处理、重试和重放死信时回到消息所属的馆。HTTP 请求用请求头 `x-tenant-id` 指定馆，命令行用 `--tenant-id`。
模块和 profile `standard-queue` 相同：`internal/module/book`、`lending`、`notice`。

`make init` 之后准备两个馆的数据，ID 相同、书名和借阅规则不同：

```bash
for t in a b; do
  go run ./cmd/app book add --tenant-id $t --isbn 9780132350884 --title "Branch $t: Clean Code" --copies 10   # 图书 1
  go run ./cmd/app book add --tenant-id $t --isbn 9780134190440 --title "The Go Programming Language"          # 图书 2，只有一册
  go run ./cmd/app lending reader add --tenant-id $t --name Alice   # 读者 1
  go run ./cmd/app lending reader add --tenant-id $t --name Bob     # 读者 2
done
go run ./cmd/app lending policy set --tenant-id a --max-loans 3 --loan-days 15
go run ./cmd/app lending policy set --tenant-id b --max-loans 10 --loan-days 30
```

一个终端运行 `make run`，另一个运行 `make consumer`。先看两馆 ID 相同的提醒都能完成：

```bash
for t in a b; do
  curl -s -H "x-tenant-id: $t" localhost:8080/loans --json '{"reader_id":2,"book_id":2}'            # 两馆都是借阅记录 1
  curl -s -H "x-tenant-id: $t" localhost:8080/subscriptions --json '{"reader_id":1,"book_id":2}'
  curl -s -H "x-tenant-id: $t" -X POST localhost:8080/loans/1/return
done
go run ./cmd/app notice list --tenant-id a   # 一条，"event_id": "return:1"，"reader_id": 1
go run ./cmd/app notice list --tenant-id b   # 也是一条：两馆各自去重，互不影响
```

再看各馆的借阅规则：两馆的读者 1 各借 3 本，借第 4 本时甲馆拒绝、乙馆成功：

```bash
for t in a b; do
  for i in 1 2 3 4; do
    curl -s -o /dev/null -w "$t #$i: %{http_code}\n" -H "x-tenant-id: $t" localhost:8080/loans --json '{"reader_id":1,"book_id":1}'
  done
done
# a #1~#3 是 201，a #4 是 409（甲馆每人最多 3 本）；b #1~#4 都是 201（乙馆每人最多 10 本）
curl -s -H 'x-tenant-id: a' 'localhost:8080/readers/1/loans?active=true'   # due_at 是借出后 15 天，乙馆是 30 天
```

交替查询两馆的图书 1，缓存预热后仍然各自返回自己的书名：

```bash
for i in 1 2; do for t in a b; do curl -s -H "x-tenant-id: $t" localhost:8080/books/1 | grep -o '"title":"[^"]*"'; done; done
# "title":"Branch a: Clean Code"
# "title":"Branch b: Clean Code"
# ……（重复一遍，结果相同）
curl -s localhost:8080/books/1                        # 400，"detail":"缺少租户"：没带租户
curl -s -H 'x-tenant-id: zzz' localhost:8080/books/1  # 400，"detail":"租户不存在"：不会落到别的馆
```

`detail` 按 `lang.default_language`（`zh-CN`）翻译，请求带 `-H 'Accept-Language: en'` 时是英文（`Missing tenant`、`Unknown tenant`），见下面的“提示语的语言”。

故障恢复：profile `standard-queue` 的三项演练在这里同样适用，请求加 `-H 'x-tenant-id: <馆>'`，命令加 `--tenant-id <馆>`。
比如 `fail_reader_ids: [1]`、`fail_attempts: 0` 时两馆各有一条消息进死信，改回 `[]` 后一次
`go run ./cmd/app queue dead-letter replay notice.notifier --all` 把两条都重放到各自的馆；
`go run ./cmd/app job run notice:relay` 逐个馆补发发件箱。新馆的加法见下面的“租户”一节。
