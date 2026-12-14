# drugox-saas

简体中文 | [English](README.en.md)

基于 [drugox](https://github.com/qq1060656096/drugox) 的多租户 Go 应用：HTTP、配置、日志、多语言、MySQL、Redis、缓存和消息队列，每个租户一个库。请求用请求头 `x-tenant-id` 指明租户。带三个示例模块：文章的增删改查 `article`，数据存在租户的库里；`webhook`，接收 webhook 写进 Kafka，由消费者处理；`mail`，把邮件写进存在 MySQL 里的队列，由消费者发送。开发约定见 [AGENTS.md](AGENTS.md)，多租户怎么工作见其中的「多租户」。

## 运行

需要 Docker（带 Compose v2）。

```bash
cp .env.example .env    # 本地环境变量，按需修改
docker compose up       # 启动 MySQL 9.7、Redis 8.8、Kafka 4.3、应用和消费者
```

MySQL 第一次启动（数据卷为空）时建平台库 `drugox_saas` 和两个示例租户库 `tenant_1`、`tenant_2`（`docker/mysql/01-tenants.sql`），租户 ID 分别是 `1`、`2`。应用启动前，migrate 服务先执行还没执行的数据库迁移（`go run ./cmd/app migrate up`：平台库建队列的表，每个租户库建文章表），再建配置里还没有的 topic（`queue topic create --all`）和消费组（`queue consumer create --all`）；应用用 air 热重载运行：修改 `.go`、`.yaml`、`.toml` 文件后自动重新编译、重启。consumer 服务运行所有消费组（`queue consumer run --all`），不热重载，改了代码后 `docker compose restart consumer`。第一次启动要下载依赖、编译，需要等一会儿。也可以 `make up` 后台启动（等到都健康后返回），`make logs` 看日志，`make down` 停止（MySQL 的数据卷保留，Kafka 的数据清空）。

宿主机端口默认是应用 8080、MySQL 13306、Redis 16379、Kafka 19092。端口被占用时在 `.env` 里设置 `APP_PORT`、`MYSQL_PORT`、`REDIS_PORT`、`KAFKA_PORT`，见 `.env.example`。

试一下（默认语言是中文，`Accept-Language` 或 `?lang=en` 可以切换语言）：

```bash
curl http://localhost:8080/readyz                     # {"status":"ok","checks":{"database":"ok","redis":"ok"}}，不用带租户
curl -X POST http://localhost:8080/articles -H 'x-tenant-id: 1' -H 'Content-Type: application/json' \
  -d '{"title":"Hello","body":"World"}'               # 201，在租户 1 新建文章，status 默认是 draft
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 1'                 # 取一篇文章，缓存 5 分钟（按租户分开）
curl 'http://localhost:8080/articles?page=1&size=20' -H 'x-tenant-id: 1'  # 分页列表，新的在前
curl -X PUT http://localhost:8080/articles/1 -H 'x-tenant-id: 1' -H 'Content-Type: application/json' \
  -d '{"title":"Hello v2","body":"World","status":"published"}'
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 2'    # 404：租户 2 的库里没有这篇文章
curl http://localhost:8080/articles/1                        # 400，{"detail":"租户无效或缺失",...}
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 3'    # 400，{"detail":"租户不存在",...}：没有 tenant_3 这个库
curl -X DELETE http://localhost:8080/articles/1 -H 'x-tenant-id: 1'       # 204
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 1'                 # 404，{"detail":"记录不存在",...}
```

示例模块也有命令行入口，和 HTTP 接口走同一套校验和业务逻辑，用 `--tenant` 指定租户（在宿主机运行时去掉前面的 `docker compose exec app`）：

```bash
docker compose exec app go run ./cmd/app article create --tenant 1 --title Hello   # 在租户 1 新建文章，打印成 JSON
docker compose exec app go run ./cmd/app article get 1 --tenant 1                  # 按 ID 打印租户 1 的一篇文章
```

开通新租户（建库、写进配置、建表）见 [AGENTS.md](AGENTS.md) 的「多租户」。

### 消息队列

队列有两个连接：`events`（Kafka）和 `main`（database 驱动，消息存在平台库的 `mqueue_` 表里），各自的 topic、生产者和消费组见 `config/config.yaml` 的 `queue` 段。所有租户共用 topic，消息带着发送时的租户，处理时读写的也是这个租户的数据。两个示例各用一个：

```bash
# webhook（events 连接，Kafka）：请求体原样发送到 topic webhook.received，响应 202 和写到的分区、offset
curl -X POST http://localhost:8080/webhooks/github -H 'x-tenant-id: 1' -d '{"action":"opened"}'   # {"partition":2,"offset":0}
curl -X POST http://localhost:8080/webhooks/github -H 'x-tenant-id: 1' -d 'a=1'                   # 也是 202；消费组 webhook.process 发现不是 JSON，不重试，直接进死信

# mail（main 连接，MySQL）：校验后发送到 topic mail.send，消费组 mail.deliver 发送（示例只记日志）
curl -X POST http://localhost:8080/mails -H 'x-tenant-id: 1' -H 'Content-Type: application/json' \
  -d '{"to":"gopher@example.com","subject":"Hello","body":"Hi"}'             # 202
docker compose logs consumer   # webhook processed、mail sent、message moved to dead letter topic，都带 x-tenant-id=1
```

队列的命令（在 consumer 容器里执行，用它编译好的程序）：

```bash
docker compose exec consumer /tmp/consumer queue topic list              # topic 和它们在 Kafka、MySQL 里的状态
docker compose exec consumer /tmp/consumer queue consumer lag            # 各消费组在每个分区上的积压
docker compose exec consumer /tmp/consumer queue dead-letter list        # 各消费组还没处理的死信
docker compose exec consumer /tmp/consumer queue dead-letter show webhook.process
```

`/mails` 只是演示，没有鉴权，不要原样部署到公网。加 topic 和消费组、处理函数要遵守的规则、死信怎么处理，见 [AGENTS.md](AGENTS.md) 的「消息队列」。

### 在宿主机运行

需要 Go 1.27 及以上。MySQL、Redis 和 Kafka 仍然用 compose 启动，应用在宿主机运行：

```bash
docker compose up -d --wait mysql redis kafka
# 把 .env 里的 DB_DEFAULT_DSN、DB_CLUSTER1_DSN、REDIS_ADDR、KAFKA_BOOTSTRAP_SERVERS 改成 127.0.0.1:13306、127.0.0.1:13306、
# 127.0.0.1:16379、127.0.0.1:19092（见 .env.example 的注释）
go run ./cmd/app migrate up                 # 执行数据库迁移（平台库和每个租户库）
go run ./cmd/app queue topic create --all   # 建 topic
go run ./cmd/app queue consumer create --all  # 建消费组
make run                                    # 热重载运行 HTTP 服务，第一次会把 air 安装到 ./bin
make consumer                               # 另开一个终端运行消费组
```

## 表结构

表结构用 drugox 的数据库迁移管理：项目的迁移文件按库分在两个目录，`migrations/default/` 在平台库上执行，`migrations/business/` 在每个租户库上各执行一遍；每个目录里各模块的迁移按建的先后排成一条序号线，文件名是 `<序号>_<日期>_<名字>.<模块>.<驱动>.sql`，如 `000001_20261212_create_articles.article._.sql`（驱动写 `_` 表示所有数据库通用）。迁移文件由 `migrations/embed.go` 嵌入程序，由应用的 `migrate up` 命令按序号执行，执行过的不会再执行。迁移只能往前：改表结构时新增一个迁移，不改已经执行过的迁移，做法见 [AGENTS.md](AGENTS.md) 的「表结构」。

```bash
drugox migrate new article add_articles_slug --group business   # 生成租户库的下一个序号的迁移文件，写好 SQL 后执行 make migrate
make migrate            # 在 compose 的 MySQL 上执行还没执行的迁移（平台库和每个租户库），新增迁移后执行
make migrate-status     # 列出每个库执行到的序号和待执行的迁移
```

`make migrate` 在 compose 的容器里执行，用的是 `.env` 里 compose 的地址；在宿主机运行时（`.env` 已改成宿主机地址）改用 `go run ./cmd/app migrate up`、`go run ./cmd/app migrate status`。

## 测试

```bash
make test               # 单元测试
make test-integration   # 集成测试：启动 compose 里的 MySQL 和 Redis，在临时的平台库和租户库上测试；Kafka 用测试进程里的 kfake
make check              # 提交前检查：格式 + vet + lint + 单元测试
```

## 构建

编译成可执行文件，在项目根目录运行（配置文件按当前目录查找）：

```bash
make build
./bin/drugox-saas migrate up && ./bin/drugox-saas queue topic create --all && ./bin/drugox-saas queue consumer create --all
./bin/drugox-saas serve                      # 一个进程
./bin/drugox-saas queue consumer run --all   # 另一个进程
```

构建生产镜像并运行（镜像里只有可执行文件、`config/` 和项目级 `translations/`，以非 root 用户运行）。HTTP 服务和消费者用同一个镜像，分别跑在不同的容器里：

```bash
make docker-build
cat > prod.env <<'ENV'
APP_ENV=prod
DB_DEFAULT_DSN=user:password@tcp(db-host:3306)/drugox_saas?parseTime=true&loc=Local&charset=utf8mb4
DB_CLUSTER1_DSN=user:password@tcp(tenant-db-host:3306)/?parseTime=true&loc=Local&charset=utf8mb4
REDIS_ADDR=redis-host:6379
KAFKA_BOOTSTRAP_SERVERS=kafka-1:9092,kafka-2:9092,kafka-3:9092
ENV
docker run -d -p 8080:8080 --env-file prod.env drugox-saas
docker run -d --env-file prod.env --stop-timeout 40 drugox-saas queue consumer run --all
```

镜像里没有 `.env`，配置里引用的环境变量用 `docker run -e`、`--env-file` 或编排工具传入。消费者收到 SIGTERM 后处理完手上的消息再退出，最多 30 秒（`handle_timeout`），停止等待时间要比它长。

迁移和队列的表、topic、消费组都要在应用之前准备好。第一次部署和每次发布新版本前，用同一个镜像按顺序执行一次 `migrate up`（平台库和 `db_names` 里的每个租户库）、`queue topic create --all`、`queue consumer create --all`，成功后再启动或更新应用和消费者。租户库要先建好、写进 `config/config.yaml` 的 `db_names`，见 [AGENTS.md](AGENTS.md) 的「多租户」：

```bash
docker run --rm --env-file prod.env drugox-saas migrate up
docker run --rm --env-file prod.env drugox-saas queue topic create --all
docker run --rm --env-file prod.env drugox-saas queue consumer create --all
```

- topic 和消费组可以由这两个命令建，也可以由运维照 `queue topic list`、`queue consumer list` 的表建好、给好权限，能不能建由后端的权限决定。已经有的不动，所以 Kafka 账号没有建 topic 的权限也能执行，只在 topic 不存在时失败，这时先让运维建好再发布；分区数、保留时间和配置不一致时只是标出来。MySQL 上要交给 DBA 执行时加 `--print-sql`，只打印 SQL。
- 生产环境的 Kafka 一般要认证：把 `config/config.yaml` 里 `events` 连接的 `security_protocol` 改成 `SASL_SSL`，再加上 `sasl_mechanism`、`sasl_username`、`sasl_password`（值用环境变量传入）。
- `migrate up` 不加锁，几个进程同时执行会互相冲突：这三步在发布流程里单独执行一次，不要写进每个副本的启动命令。
