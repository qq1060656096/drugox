# drugox-queue

简体中文 | [English](README.en.md)

`book` 是项目唯一的示例模块。HTTP 和命令行批量提交图书，消费组 `book.importer` 在独立进程里逐条校验、按 ISBN 去重并入库。图书存在 `runtime/app.db`，消息和消费进度存在 `runtime/queue.db`。无需 MySQL、Redis 或 Kafka。开发约定见 [AGENTS.md](AGENTS.md)。

## 本地运行

需要 Go 1.27 或更新版本和 C 编译器（SQLite 驱动需要 cgo）。在生成的项目根目录执行：

```bash
cp .env.example .env
make migrate
make run
```

`make migrate` 确保 `runtime/` 存在，执行 `default` 和 `queue` 的迁移，再创建 topic 和消费组。重复运行不会清空数据。`make run` 启动支持热重载的 HTTP 服务，默认监听 `:8080`。`serve` 不消费消息，先不要启动消费者。

## 从积压到入库

在另一个终端提交一个批次：第一本合法，第二本的 ISBN 和第一本相同，第三本的 ISBN 无效。

```bash
curl -i http://localhost:8080/books/import -H 'Content-Type: application/json' -d '[
  {"isbn":"978-0-13-235088-4","title":"Clean Code"},
  {"isbn":"9780132350884","title":"Duplicate"},
  {"isbn":"invalid","title":"Invalid Book"}
]'
curl -sS http://localhost:8080/books
go run ./cmd/app queue consumer lag
```

接口返回 `202 {"accepted":3}`，表示三条消息已写入 `book.import`，**不代表三本书已入库**。在空库上首次运行时，图书列表仍为空，`book.importer` 的总积压为 3。

在单独的终端运行消费者（Ctrl-C 停止，改代码后需重启）：

```bash
make consumer
```

等积压归零后查看结果：

```bash
go run ./cmd/app book list
go run ./cmd/app book get 1
go run ./cmd/app queue dead-letter show book.importer --limit 10
```

首次运行只会新增一本 `Clean Code`，无效 ISBN 对应一条死信。已有数据时请把 `1` 换成列表里的实际 ID。可以用文件或标准输入代替 HTTP，输入格式相同：

```bash
printf '%s\n' '[{"isbn":"9780131103627","title":"The C Programming Language"}]' | go run ./cmd/app book import
# 也可运行 go run ./cmd/app book import books.json
```

## 接口与失败处理

| HTTP 接口 | 行为 |
| --- | --- |
| `POST /books/import` | 提交 1～100 本书组成的 JSON 数组，输入最多 1 MiB。格式错误返回 400，批次大小不符返回 422，整批发送成功才返回 202 |
| `GET /books?page=1&size=20` | 按 ID 倒序分页，返回 `items`、`total`、`page`、`size` |
| `GET /books/{id}` | 查询已入库的图书，不存在返回 404 |
| `PUT /books/{id}` | 用 `{"title":"New title"}` 修改书名，ISBN 不可修改 |
| `DELETE /books/{id}` | 删除后返回 204，该 ISBN 此后可以重新导入 |

- 生产者 `book` 先去掉 ISBN 中的空格和连字符，以此为 key，每本书一条消息，整批同步调用一次 `Send`。发送失败时不能假定没有写入；可重发，重复 ISBN 不会覆盖现有书名。
- 消费者检查 ISBN-13 的前缀和校验位，书名去掉首尾空白后应为 1～200 个字符。消息解码或校验失败不重试，直接进入 `book.importer.dlq`，不影响同批其他书。
- 数据库写入失败时原地重试，一共处理 5 次，间隔从 1 秒起每次翻倍，还失败就进入死信。`queue dead-letter replay book.importer` 在当前进程里用同一个处理函数重新处理死信，适合排除故障后补做；错误的书号应改正后重新提交，再用 `queue dead-letter skip` 跳过原来的死信，原样重放不会修正数据。

## 添加模块和测试

`drugox module new order_item` 从 CLI 内嵌的 `lite` 引用 `article` 样板，生成普通 SQLite CRUD 模块和 `migrations/default/` 下的建表迁移，不复制 `book` 的 topic 和消费者。按提示在 `cmd/app/main.go` 注册后运行 `make migrate`。保留 `.drugox.yaml` 中的 `profile: queue`。

`make test` 使用临时 SQLite 数据库验证导入、去重和死信，无需外部服务。`make check` 还检查格式、vet 和 lint。

## 部署

在目标平台上编译，在项目根目录运行：

```bash
make build
./bin/drugox-queue migrate up
./bin/drugox-queue queue topic create --all
./bin/drugox-queue queue consumer create --all
./bin/drugox-queue serve                      # 一个进程
./bin/drugox-queue queue consumer run --all   # 另一个进程
```

前三步只从一个地方执行，不要写进每个进程的启动命令。

也可以构建生产镜像。迁移、创建 topic 和消费组、HTTP 服务和消费者都挂同一个可写持久卷到 `/app/runtime`，保存两个库及其 WAL 文件：

```bash
make docker-build
docker volume create drugox-queue-runtime
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue migrate up
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue topic create --all
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer create --all
docker run -d -p 8080:8080 -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue
docker run -d -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer run --all
```

镜像里没有 `.env`，配置里引用的环境变量用 `docker run -e` 或编排工具传入。两个容器要在同一台机器上运行，持久卷不要放在 NFS 等网络文件系统上。
