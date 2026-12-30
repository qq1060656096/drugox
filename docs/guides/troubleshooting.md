# 常见问题

按遇到的阶段排列，每条先写看到的现象或报错，再写原因和怎么办。命令在生成项目的根目录运行，应用的命令写成 `go run ./cmd/app ...`。命令行的提示按语言显示，下面写的是英文原文。

## 安装和生成

### 装好后找不到 drugox 命令

`go install` 把命令装在 `$(go env GOPATH)/bin`（设了 `GOBIN` 时是它），这个目录要在 `PATH` 里。在项目里不需要全局的命令，用 `go tool drugox`。

### `target directory is not empty`

`drugox new` 只在不存在或空的目录里生成，不覆盖任何文件。换一个目录，或者先清空它。

### `this project depends on drugox ..., but this command is drugox ...`

全局装的 `drugox` 和项目依赖的版本不同。在项目里用 `go tool drugox module new ...`，它的版本由 `go.mod` 固定，见[升级 drugox](upgrade.md)。

### `--with-queue needs a message queue, but .drugox.yaml says queue: none`

项目生成时没选消息队列，`module new` 的 `--with-queue`、`--consume` 和 `module consumer add` 用不了。不用重新生成项目：在项目根目录执行 `go tool drugox queue add database`（用 Kafka 时写 `kafka`），它把队列的配置、迁移和 Makefile 的目标补上，并把 `.drugox.yaml` 的 `queue` 改过来，见[给已有的项目加消息队列](../../cmd/drugox/README.md#给已有的项目加消息队列)。

### `this project has no database (.drugox.yaml says db: none)`

项目是用 `drugox new --profile hello` 生成的：这个 profile 没有数据库，而 `module new` 生成的模块和 `migrate new` 生成的迁移都要数据库，所以这两个命令拒绝执行。不用数据库的模块要手写，照 `internal/module/hello`；要带数据库的模块时，用 `drugox new --profile empty`（不写 `--profile` 也是它）或别的带数据库的 profile 生成项目。

### `profile "hello" has no database, cache or message queue, so it cannot be used with --db`

`--profile hello` 不接受 `--db`、`--cache`、`--queue`。要用数据库、缓存或队列时从 `--profile empty` 开始，见 [drugox 命令行：创建项目](../../cmd/drugox/README.md#创建项目)。

## 编译

### `cgo: C compiler "..." not found`

SQLite 和 Oracle 的驱动用 cgo，编译要有 C 编译器：macOS 上 `xcode-select --install`，Debian、Ubuntu 上 `apt install build-essential`。生成的 `Makefile` 明确打开了 cgo，所以没有编译器时在编译阶段就报错。

### `Binary was compiled with 'CGO_ENABLED=0', go-sqlite3 requires cgo to work`

SQLite 项目编译时关掉了 cgo：没有 C 编译器时 `go build` 会自动关掉 cgo，照样编译成功，打开数据库时才报这个错。装上 C 编译器后用 `make build`，或者 `CGO_ENABLED=1 go build ...`。

在 Mac 上用 `GOOS=linux go build` 编译 Linux 的程序也是这样：指定别的平台时 go 默认关掉 cgo。做法见下一条。

### 在 Mac 上编译 Linux 的程序时报 `implicit declaration of function` 或 `undefined`

SQLite 和 Oracle 的驱动用 cgo，本机的 C 编译器编译不了 Linux 的代码，只指定 `GOOS=linux` 不行：

- `GOOS=linux make build`：Makefile 打开了 cgo，编译到 `runtime/cgo` 时报 `implicit declaration of function 'setresuid'` 之类的错。
- `GOOS=linux go build`：go 关掉了 cgo。Oracle 项目编译失败，报 godror 的 `undefined: ShutdownMode` 等；SQLite 项目编译成功，打开数据库时才报上一条的错。

用 `docker build --platform` 构建镜像，只要程序文件时从镜像里拷出来，见[部署：在 Mac 上编译 Linux 的程序](deploy.md#在-mac-上编译-linux-的程序)。

### 编译时报 `signal: killed`

```text
github.com/redis/go-redis/v9: /usr/local/go/pkg/tool/linux_arm64/compile: signal: killed
```

内存不够，编译进程被系统杀掉了。不管项目用不用 Redis，都要编译 Redis 客户端 go-redis，光这一个包就要约 1.6 GB。第一次 `make build` 的内存峰值约 1.7 GB，`make test`（打开了 `-race`）约 2.2 GB。机器、容器和 CI 要留出 2 GB 以上，跑 `make test` 的留 3 GB。编译过的包有缓存，以后只编译改了的。这一节的数字是在 macOS（Apple 芯片）上量的，别的系统会有出入。

内存加不上去时，先一次只编译一个包、让编译器更勤地回收内存，峰值约 1.2 GB，编译慢一些：

```bash
export GOGC=20 GOFLAGS=-p=1
make build
```

还不够时，再关掉 go-redis 这一个包的编译优化，峰值约 0.9 GB。这样编译的程序读写 Redis 会慢一些，只用于开发和测试：

```bash
export GOGC=20 GOFLAGS="-p=1 '-gcflags=github.com/redis/go-redis/v9=-N -l'"
make build
```

构建镜像时报这个错，先把 Docker 能用的内存调大；调不了时，在 `Dockerfile` 里 `go build` 那一行前面加 `ENV GOGC=20 GOFLAGS=-p=1`。也可以在内存够的机器上构建好镜像再拿过去：这么多内存只有编译时才要。

### `DPI-1047: Cannot locate a 64-bit Oracle Client library`

Oracle 驱动运行时要 Oracle Instant Client。在运行的机器上装好它；macOS 上在 DSN 里用 `libDir="..."` 指定目录。生成的 `Dockerfile` 用的是带 Instant Client 的镜像，见 [mdb：oracle](../../mdb/README.md#oracle)。

### 镜像里报 `GLIBC_x.xx not found`

用 cgo 编译的程序动态链接 glibc，编译和运行的基础镜像版本要一致。生成的 `Dockerfile` 已经配好；改了其中一个基础镜像时，另一个跟着改。

## 启动和配置

先执行 `go run ./cmd/app config check`：它不连任何服务，配置的问题一次全部报出来。

### `mconfig: missing environment variables: ...`

配置里引用了 `${VAR}`，但这个变量没设置，又没写默认值。设置环境变量，或者写进项目根目录的 `.env`（开发用），或者在配置里写成 `${VAR:-默认值}`，见 [mconfig：环境变量](../../mconfig/README.md#环境变量)。

### `app: unknown config section "..."`

顶层段只能是组件的段和已注册模块的名字。段名拼错了；或者模块已经从 `cmd/app/main.go` 里删掉，它的配置段还在。

### `make up` 报 `docker: unknown command: docker compose`

Docker 没有 compose 插件。Docker Desktop 自带；Linux 上装 `docker-compose-plugin` 包。只装了独立的 `docker-compose`（v2 以上，`make up` 用了 `--wait`）时，执行 `make up COMPOSE=docker-compose`、`make down COMPOSE=docker-compose`，或者先 `export COMPOSE=docker-compose`。

### `app: ping database: ...`

启动时连不上数据库。MySQL 等数据库的项目先 `make up` 用 docker compose 启动服务，再检查 `config check` 打印的 DSN（密码已打码）。Redis 连不上时是 `app: ping redis: ...`。

### `database.default.default.dsn: not a valid URL, percent-encode special characters ...`

`postgres://`、`sqlserver://`、`oracle://` 这类 URL 形式的连接串里，密码有没转义的特殊字符。在密码里把 `@` 写成 `%40`、`/` 写成 `%2F`、`?` 写成 `%3F`、`#` 写成 `%23`、`%` 写成 `%25`，如密码 `a/b` 写成 `postgres://app:a%2Fb@db:5432/shop`。MySQL 的连接串不是 URL，密码照原样写，不要转义。

### `mysql: unknown network in dsn`

MySQL 的连接串漏写了 `tcp(...)`：要写成 `user:password@tcp(host:port)/dbname`，不能写成 `user:password@host:port/dbname`。

### `app: listen ...: address already in use`

端口被占了。改 `.env` 里的 `HTTP_ADDR`，或者配置的 `http.addr`。

### 客户端收到空响应（`Empty reply from server`、502），访问日志却是 200

处理时间超过了 `http.write_timeout`（默认 30s），响应发不出去，访问日志里这个请求是 WARN 级别，带 `write_timeout_exceeded=true`。处理没有被取消，写操作可能已经成功，重试前先确认。查清慢在哪里，再设一个比 `write_timeout` 小的 `http.request_timeout`，见 [http 段](../../app/README.md#http-段)。

SSE 等一直推送的响应每隔 30s 断一次也是这个原因，处理器要先取消写期限，见 [SSE 和流式响应](../../mhttpx/README.md#sse-和流式响应)。

### 发布的程序报 `unknown command "migrate"`

项目是用 `drugox new --commands` 生成的，发布的程序只有列出的自带命令。迁移等用 `make build-ops` 编译的程序执行；开发时 `make init` 等目标已经带上了 `-tags drugox_app_all_commands`，见[只挂需要的自带命令](../../app/README.md#只挂需要的自带命令)。

## 数据库和迁移

### 迁移执行到一半失败

`migrate up` 出错就停。PostgreSQL、SQLite、SQL Server 上失败的迁移整个回滚，改好迁移文件重新执行即可；MySQL、Oracle 的 DDL 自动提交，失败前执行过的语句已经生效，先手工修好数据库，再改好迁移文件重新执行，见 [mmigrate：执行过程](../../mmigrate/README.md#执行过程)。已经执行过的迁移不要改，改表结构用 `go tool drugox migrate new` 新增迁移。

文件里写了 `-- +mmigrate NoTransaction` 时，PostgreSQL、SQLite、SQL Server 上也不回滚，要和 MySQL 一样先手工撤销已经生效的语句，直接重新执行会报 `column "…" of relation "…" already exists` 这类错误。PostgreSQL 的 `CREATE INDEX CONCURRENTLY` 失败后还会留下无效的索引，要先 `DROP INDEX CONCURRENTLY`，不能只加 `IF NOT EXISTS`，步骤也在上面的链接里。

### 迁移报 `Table '…' already exists`

库里在用迁移之前就有这张表，PostgreSQL 上报的是 `relation "…" already exists`。不要给建表迁移加 `IF NOT EXISTS` 绕过去：结构不一样时也会记成执行过，读写时才出错。照 [mmigrate：接手已有的库](../../mmigrate/README.md#接手已有的库)写一个基线迁移。如果是 MySQL、Oracle 上这个迁移上次执行到一半失败，表是它自己建的，见上一节。

### 迁移报 `applied migration does not match its file`

执行过的迁移被删掉、换掉或者改过。迁移只执行一次，再改也不会生效，所以 `migrate up` 停下，这个库一个迁移都不执行。错误里写着是哪个序号：

- `version 000008 was applied as … of module …, but the file is now …`：新建的迁移用了执行过的序号，多半是删掉了执行过的迁移，或者两个分支各加了一个。从 git 找回原来的文件，把新的改成下一个序号；原来的表不要了，再加一个 `DROP TABLE` 的迁移。
- `… was changed after it was applied`：恢复原来的文件，把改动写成新的迁移，如 `ALTER TABLE`。

只有自己用的开发库也可以删掉重建，再执行 `make init`。其他情况见 [mmigrate：只能往前](../../mmigrate/README.md#只能往前)。

### 迁移报 `mmigrate_history has records missing from mmigrate_applied`

升级到 0.4 后又退回 0.3 执行过迁移，这些记录只在旧的记录表里。`migrate up` 停下，免得把它们再执行一遍。照[在 0.3 和 0.4 之间回退](upgrade.md#在-03-和-04-之间回退)补上记录再执行。

### SQLite 报 `database is locked`，接口偶尔返回 500

几个进程（两个 `serve`，或者 `serve` 加消费者、命令行）同时写同一个 SQLite 文件，而事务是先查后写的，如图书示例登记时先查 ISBN 再插入：两个事务都读过之后，后写的那个不等待、直接失败。在 `config/config.yaml` 里业务库的连接串后面加 `&_txlock=immediate`，让事务一开始就排队拿写锁；新生成的项目已经带着它。原因见 [mdb：SQLite](../../mdb/README.md#sqlite)。写入多到排队超过 `_busy_timeout`（5 秒）时还是会报这个错，这时该换 MySQL 或 PostgreSQL 了。

### 几个实例启动时同时执行迁移，有的报错

`migrate up` 不加锁。只在部署流程里单独执行一次，不要写进每个副本的启动命令，见[部署和运维](deploy.md#部署顺序)。

## 多租户

### `Missing tenant`、`Invalid tenant ID`、`Unknown tenant`（HTTP 400）

只有每个租户一个库的项目（`drugox new --profile tenant-db`）会遇到：三种都是分租户的模块用不了当前租户，不分租户的模块不看租户。提示语按 `lang.default_language` 翻译，生成的项目是 `zh-CN`，看到的是“缺少租户”“租户 ID 不合法”“租户不存在”：

- `Missing tenant`（命令行是 `Missing tenant; pass it with --tenant-id`）：没有指定租户。HTTP 请求带上请求头 `x-tenant-id`，命令行加 `--tenant-id <租户>`。
- `Invalid tenant ID`：租户 ID 不合规。框架只接受 1~64 个字母、数字或 `_` `.` `@` `+` `-`，第一个是字母或数字；`tenant-db` 的项目在 `internal/infra/idb` 的 `TenantID` 里再要求只用小写字母、数字和 `_`（这样才能做库名 `tenant_<id>`），项目可以改这条规则。
- `Unknown tenant`：独立库多租户时，这个租户在配置里没有库，见[部署和运维：新租户的库](deploy.md#新租户的库)。

### 注册返回 503，错误码 `NO_DATABASE_AVAILABLE`

几家租户合用一个业务库的项目（`drugox new --profile saas`）会遇到：没有业务库能收新租户。日志里是 `tenants: no configured business database accepts new tenants, use the command tenants database add or open`。

执行 `tenants database list`，看每个库的 `configured`（当前进程能否生成连接配置）和收不收新租户：

- 列表是空的，或者少了某个库：先[登记业务库并执行迁移](deploy.md#新租户的库)。
- 库都登记了，但不收新租户：执行 `tenants database open <库名>`。
- `configured` 是 `false`：核对登记的主机、端口和 `database.business.default` 配置。

列表和服务结果不一致时，核对两者使用的公共库和业务库配置是否一致。`configured` 不检查网络连通性。

### 登录后访问接口返回 500，日志里有 `idb: business database not configured`

检查 `tenant.db_name` 能否匹配 `business_database.name`，并核对登记的主机、端口和 `database.business.default` 的配置。旧库升级后需要补齐地址，见[部署和运维：新租户的库](deploy.md#新租户的库)。

## 消息队列

### 发了消息没人处理，`queue consumer lag` 一直涨

消费者不在 `serve` 里，`make run` 不消费消息。另开终端运行 `make consumer`（即 `queue consumer run --all`）；部署时单独运行消费者进程。

先用 `queue status` 看一眼：一个消费组一行，`LAG` 是积压，`DEAD_LETTERS` 是待处理的死信。`LAG` 不为 0 而且不降，就是这个消费组没有在运行或者处理得慢；要看各分区时用 `queue consumer lag`。

### 消费者进程被杀掉后，消息过了四十多秒才接着处理

现象：消费者进程异常退出（`kill -9`、内存不够被杀、机器断电）之后，别的消费者进程、或者马上重新启动的进程，要过四十多秒才开始处理它原来那几个分区上的消息；这期间 `queue status` 的 `LAG` 不降。用 Ctrl-C、`docker stop` 正常停止时没有这段等待。

原因：异常退出的进程来不及退出消费组，别的进程要等满消费组的 `session_timeout`（生成的配置是 `45s`）没收到它的心跳，才认定它挂了、接手它的分区。消息没有丢，过了时间自己恢复。

怎么调：把 `config/config.yaml` 里这个消费组的 `session_timeout` 调小，如 `15s`，重启消费者生效。调得太小，进程只是卡一下也会被当成挂了，手上的消息会被处理两遍；Kafka 上还要在 broker 允许的范围内。见 [mqueue：进程退出后谁接手](../../mqueue/README.md#进程退出后谁接手)。

### 同一条消息被处理了两次

队列的投递是至少一次：处理完还没提交位置时进程退出、分区被别的进程接手、处理函数重试、重放死信，都会让同一条消息再处理一遍。这不是故障，处理函数要自己保证处理几次结果都一样：按业务键或事件 ID 加唯一索引去重，做法和示例见 [mqueue：重复和幂等](../../mqueue/README.md#重复和幂等)。

### `mqueue: topic not found in the backend: topic ... on connection ..., create it with queue topic create`

消费者运行前检查订阅的 topic 和死信 topic 都存在。执行 `queue topic create --all`（`make init` 里有），再执行 `queue consumer create --all`。

### `table mqueue_partitions does not exist, run migrate up first`

数据库做队列后端时，队列的表由迁移建。先执行 `migrate up`（`make init` 里有）。`queue` 的子命令把这个错误显示成“连接 … 用的库 … 里还没有队列的表”，应用发送消息时返回的是标题里的原文。

队列连接用了 `database` 段里新的分组时，`migrations/<分组>/` 里也要有建表的迁移：把 `migrations/queue/` 里的那个文件拷贝过去，再执行 `migrate up`。

执行过 `migrate up` 还报这个错，而且队列库和业务库配成了同一个库（`DB_QUEUE_DSN` 和 `DB_DSN` 一样）：这是早先版本的问题，迁移记录不分组，业务迁移执行过序号 1，队列的迁移就被当成执行过而跳过。升级 drugox 后再执行一次 `migrate up`（不带 `--group`）就会补上，见 [mmigrate：记录表](../../mmigrate/README.md#记录表)。

### 处理失败的消息去哪了

处理函数返回错误时原地重试，一共处理 `attempts` 次；用完后按消费组的 `on_exhausted`：`dead_letter` 进死信，`queue status` 的 `DEAD_LETTERS` 一列是各消费组待处理的死信条数，用 `queue dead-letter list`、`show`、`replay`、`skip` 查看和处理；`drop` 记日志后丢弃。见 [mqueue：失败处理](../../mqueue/README.md#失败处理)。
