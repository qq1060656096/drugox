本项目演示图书借还（事务与并发）：登记读者，借书、还书，本馆的借阅规则（每人最多借几本、借期几天）。
借书在一个事务里检查借阅上限、借出一册、写借阅记录，两个请求同时借最后一册时只有一个成功；
还书在一个事务里写还书时间、还回一册，中途失败时一起回滚。事务提交后删除图书的详情缓存，查到的是提交后的可借册数。
代码在 `internal/module/book`（馆藏和库存）和 `internal/module/lending`（借阅），不需要消息队列。

`make init` 之后准备一本只有一册的书和两位读者：

```bash
go run ./cmd/app book add --isbn 9780132350884 --title "Clean Code" --copies 1
go run ./cmd/app lending reader add --name Alice     # 读者 1
go run ./cmd/app lending reader add --name Bob       # 读者 2
go run ./cmd/app lending policy show                 # 默认每人最多 5 本、借期 30 天，用 lending policy set 修改
```

`make run` 启动服务后（借书、还书只有 HTTP 接口）：

```bash
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'   # "available":1
# 两位读者同时借这唯一的一册：一个 201，一个 409（这本书没有可借的册数）
for r in 1 2; do
  curl -s -o /dev/null -w "reader $r: %{http_code}\n" localhost:8080/loans --json "{\"reader_id\":$r,\"book_id\":1}" &
done; wait
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'   # "available":0
curl -s -X POST localhost:8080/loans/1/return                   # 200，returned_at 有值
curl -s -X POST localhost:8080/loans/1/return                   # 409，"detail":"这次借阅已经还过了"
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'   # "available":1
```

演练中途失败：把 `config/config.yaml` 里的 `lending.fail_return` 改成 `true`（`make run` 会自动重启），再借再还：

```bash
curl -s localhost:8080/loans --json '{"reader_id":1,"book_id":1}'   # 201，借阅记录 2
curl -s -X POST localhost:8080/loans/2/return
# 500，"detail":"按演练配置 lending.fail_return 还书失败，没有改动任何数据"
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'      # 仍然是 0
curl -s 'localhost:8080/readers/1/loans?active=true'               # 借阅记录 2 还没还
curl -s localhost:8080/readers/1                                  # active_loans 仍然是 1
```

库存、借阅记录和读者的借阅数一起回滚，详情缓存也和提交结果一致。把 `fail_return` 改回 `false` 后再还一次就成功了。
借阅上限、并发借书和回滚在 `internal/module/lending/data` 的测试里也有覆盖（`make test`）。
