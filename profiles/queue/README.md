# drugox-queue

简体中文 | [English](README.en.md)

在 `lite` 的单机文章服务上增加 SQLite 消息队列。`article` 提供 HTTP 和命令行增删改查，读写 `runtime/app.db`。独立的 `webhook` 模块把收到的请求写入 `runtime/queue.db`，由另一个进程消费。无需缓存、MySQL、Redis 或 Kafka。开发约定见 [AGENTS.md](AGENTS.md)。

## 本地运行

需要 Go 1.27 或更新版本，以及 C 编译器（SQLite 驱动需要 cgo）。在生成的项目根目录执行：

```bash
cp .env.example .env
make migrate
make run
```

`make migrate` 确保 `runtime/` 目录存在，执行 `default` 和 `queue` 两个分组的迁移，再创建配置里声明的 topic。重复运行不会清空数据。`make run` 热重载启动 HTTP 服务，默认监听 `:8080`；不需要热重载时用 `go run ./cmd/app serve`。

另开一个终端运行消费者。`serve` 不消费消息，文章功能也不依赖消费者：

```bash
make consumer          # Ctrl-C 停止；改了代码后重新执行
```

用命令行新建文章，再用 HTTP 读取（把 `1` 换成实际返回的 ID）：

```bash
go run ./cmd/app article create --title First
curl -sS http://localhost:8080/articles/1
```

试一下队列。消息写入后接口返回 202，消费者处理有效的 JSON 时会记录 `webhook processed`，无效的 JSON 则直接进死信：

```bash
curl -X POST http://localhost:8080/webhooks/github -d '{"action":"opened"}'
curl -X POST http://localhost:8080/webhooks/github -d 'not json'
# 等消费者处理后查看死信和错误信息
go run ./cmd/app queue dead-letter show webhook_process --limit 10
```

## 添加模块

`drugox module new order_item` 以 `internal/module/article` 为样板，复制 `entry`、`service`、`biz`、`data` 四层，并在 `migrations/default/` 下生成 SQLite 建表迁移。按命令输出在 `cmd/app/main.go` 注册模块，再运行 `make migrate`。生成器不添加 topic 或消费者，也不改动 `migrations/queue/`。需要队列时参考 `internal/module/webhook`。

## 测试

```bash
make test    # 使用临时 SQLite 数据库，不需要外部服务
make check   # 提交前检查：格式 + vet + lint + 单元测试
```

## 部署

在目标平台上编译，在项目根目录运行：

```bash
make build
./bin/drugox-queue migrate up && ./bin/drugox-queue queue topic create
./bin/drugox-queue serve                  # 一个进程
./bin/drugox-queue queue consumer run     # 另一个进程
```

也可以构建生产镜像。迁移、创建 topic、HTTP 服务和消费者都挂同一个可写持久卷到 `/app/runtime`，保存两个库及其 WAL 文件：

```bash
make docker-build
docker volume create drugox-queue-runtime
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue migrate up
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue topic create
docker run -d -p 8080:8080 -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue
docker run -d -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer run
```

镜像里没有 `.env`，配置里引用的环境变量用 `docker run -e` 或编排工具传入。两个容器要在同一台机器上运行，持久卷不要放在 NFS 等网络文件系统上。
