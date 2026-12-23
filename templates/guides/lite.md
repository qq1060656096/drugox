本项目演示图书管理（基础入门）：命令行登记图书，HTTP 查询、修改和删除。ISBN 去掉空格和连字符后在馆内唯一，
重复登记不会覆盖原书。代码在 `internal/module/book`，表结构在 `migrations/business/` 里模块是 `book` 的迁移。

`make init` 之后登记图书：

```bash
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code" --copies 2
# {
#   "id": 1,
#   "isbn": "9780132350884",
#   "title": "Clean Code",
#   "copies": 2,
#   "available": 2,
#   ...
# }
go run ./cmd/app book add --isbn "978 0132350884" --title "Another"
# 错误：ISBN 9780132350884 已经登记过，是图书 1
go run ./cmd/app book add --isbn invalid --title "Bad"
# 错误：ISBN invalid 不合法：要 13 位数字，最后一位校验码要正确；空格和连字符会被忽略
```

`make run` 启动服务后：

```bash
curl -s localhost:8080/books/1                     # 详情{{if ne .Cache "none"}}，读缓存 cache.bins.default{{end}}
curl -s -X PUT localhost:8080/books/1 --json '{"title":"Clean Code (2nd)","copies":3}'
curl -s localhost:8080/books --json '{"isbn":"9780134190440","title":"The Go Programming Language"}'   # 201，图书 2
curl -s localhost:8080/books --json '{"isbn":"978-0-13-419044-0","title":"Again"}'
# 409，"detail":"ISBN 9780134190440 已经登记过，是图书 2"
curl -s -X DELETE -w '%{http_code}\n' localhost:8080/books/2   # 204
curl -s localhost:8080/books/2                     # 404，"detail":"图书不存在"
```

停掉服务再启动，`go run ./cmd/app book list` 里图书 1 还在，书名是修改后的：数据在{{if eq .DB "sqlite"}} `runtime/app.db` 里{{else}}业务库（`.env` 的 `DB_DSN`）里{{end}}。
有册数借出时不能删除图书，也不能把册数改得比借出的少（409）：借阅见 profile `standard`。
