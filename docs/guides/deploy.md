# 部署和运维

这篇按上线的顺序讲 drugox 生成的项目怎么构建、配置、部署，上线后怎么运维。下面用 `app` 指项目编译出的可执行文件（开发时是 `go run ./cmd/app`，镜像里是 `/app/app`）；各命令的完整说明见 [app：命令行](../../app/README.md#命令行)。

## 进程

一个可执行文件按子命令跑成几种进程：

| 进程 | 命令 | 跑几份 | 说明 |
| --- | --- | --- | --- |
| HTTP 服务 | `serve` | 按负载开多份 | 收到 SIGINT、SIGTERM 后优雅关闭，最多等 `http.shutdown_timeout`（默认 30s） |
| 消费者 | `queue consumer run --all`，或写上消费组的名字 | 按分区数开 | 每个进程是消费组里的一个成员，分区在成员之间分摊；成员比分区多时，多出来的闲着 |
| 部署步骤 | `migrate up`、`queue topic create --all`、`queue consumer create --all` | 每次部署一次 | 在部署流程里单独执行，见[部署顺序](#部署顺序) |
| 定时任务 | `job run <模块>:<任务>` | 由 crontab、K8s CronJob 按时启动 | 跑完就退出，失败时退出码非零，见 [mjob](../../mjob/README.md) |

消费者不在 `serve` 里：没有消息队列的项目只有 HTTP 服务，有消息队列的项目要另外运行消费者进程。

## 构建

| 命令 | 产出 |
| --- | --- |
| `make build` | `bin/<项目名>` |
| `make docker-build` | 镜像，名字是项目名 |
| `make build-ops` | `bin/<项目名>-ops`：带全部自带命令，只在用 `drugox new --commands` 生成的项目里有 |

生成的 `Dockerfile` 分阶段构建，最终镜像：

- 以非 root 用户运行，工作目录 `/app`，入口是 `/app/app`，默认命令是 `serve`（应用没有 `serve` 时没有默认命令）；运行别的命令时写上子命令，如 `docker run <镜像> migrate up`。
- 带着 `config/` 和 `translations/`；`runtime/` 可写，放 SQLite 库和文件日志。`.env` 不打进镜像。
- SQLite 和 Oracle 的驱动用 cgo：镜像按数据库选好了编译和运行的基础镜像，两边的 glibc 版本一致；Oracle 的运行镜像带 Instant Client。其他数据库编译成静态链接的程序。

构建镜像时下载依赖用的模块代理由构建参数 `GOPROXY` 指定，`make docker-build` 传的是本机的 `go env GOPROXY`。这个地址在容器里连不上时（如 `127.0.0.1` 上的代理），执行 `make docker-build GOPROXY=<地址>`；直接用 `docker build` 时加 `--build-arg GOPROXY=<地址>`，不加就用 Go 默认的代理。

`make docker-build` 还把 git 的 tag 或提交写进镜像里的程序，用 `docker run --rm <镜像> version` 查看部署的是哪个版本；CI 浅克隆的仓库里没有 tag，执行 `make docker-build VERSION=<版本>` 指定，见 [version](../../app/README.md#version)。

只带部分自带命令的项目（[drugox new --commands](../../cmd/drugox/README.md#只要部分自带命令)），镜像里的程序没有 `migrate`、`queue` 等命令。部署步骤用 `make build-ops` 编译的程序执行，或者另做一个用 `-tags drugox_app_all_commands` 编译的镜像，见[只挂需要的自带命令](../../app/README.md#只挂需要的自带命令)。

### 在 Mac 上编译 Linux 的程序

MySQL、PostgreSQL、SQL Server 的驱动不用 cgo，直接指定平台就行，产物是静态链接的：

```bash
GOOS=linux GOARCH=amd64 make build
```

SQLite 和 Oracle 的驱动用 cgo，要有目标平台的 C 编译器，这样编译不出能用的程序。让 Docker 按目标平台构建镜像，编译就在 Linux 里做（下面的 `shop` 换成项目名，目标是 ARM 的机器时换成 `linux/arm64`）：

```bash
docker build --platform linux/amd64 -t shop .
```

`GOPROXY`、`VERSION` 要像上面说的那样用 `--build-arg` 传。目标平台和本机的 CPU 不同时，编译在模拟的 CPU 上跑，比平时慢。

不用容器部署、只要程序文件时，从镜像里拷出来：

```bash
mkdir -p bin
id=$(docker create --platform linux/amd64 shop)
docker cp "$id":/app/app bin/shop-linux-amd64
docker rm "$id"
```

程序启动时还要读 `config/` 和 `translations/`，一起拷到目标机器。用 cgo 编译的程序动态链接 glibc：不能放进 Alpine（它用的是 musl），目标机器的 glibc 太旧时也启动不了，见[镜像里报 `GLIBC_x.xx not found`](troubleshooting.md#镜像里报-glibc_xxx-not-found)。Oracle 项目还要在目标机器上装 Instant Client。

## 配置

- 镜像里的配置是 `config/config.yaml`。按环境变的值（地址、密码）在配置里写成 `${VAR}` 或 `${VAR:-默认值}`，部署时用环境变量给。环境变量优先于 `.env`；`.env` 只在开发时用。规则见 [mconfig：环境变量](../../mconfig/README.md#环境变量)。
- 生成的配置里 `app.env` 是 `${APP_ENV:-dev}`，生产环境设 `APP_ENV=prod`。
- 设一个比 `http.write_timeout`（默认 30s）小的 `http.request_timeout`，如 `25s`，默认不设。`write_timeout` 到期不会取消处理，客户端收到空响应时数据可能已经写进去了，见 [http 段](../../app/README.md#http-段)。
- 要整份换掉配置文件时，把文件挂进容器，用 `--config` 指定。
- 上线前执行 `config check`：加载配置、展开变量、校验所有段（自己写的模块要设 [`CheckConfig`](../../app/README.md#模块配置) 它的段才会被查到），打印生效的配置（密码打码），出错时退出码非零。它不连数据库，可以放进流水线，见 [config check](../../app/README.md#config-check)。

## 部署顺序

```bash
app config check                   # 配置能加载，各段校验通过
app migrate up                     # 执行迁移：只从一个地方执行一次
app queue topic create --all       # 有消息队列时：建出还没有的 topic，已有的不动
app queue consumer create --all    # 给消费组定下起始位置，已有的不动
# 然后启动或滚动更新 serve 和 queue consumer run --all
```

- **先建好库。** 迁移不建库，profile `saas`、`tenant-db` 每种数据库的建库语句在项目 `README.md` 的“初始化和运行”一节。SQL Server 上自己建库要写排序规则，如 `CREATE DATABASE app COLLATE Latin1_General_100_CI_AS_SC`：实例默认的 `SQL_Latin1_General_CP1_CI_AS` 和中文环境常见的 `Chinese_PRC_CI_AS` 比较时忽略 emoji 和生僻字，`奶瓶` 和 `奶瓶🍼` 会撞唯一索引，查询也会查到别的行。以后再改库的排序规则不影响已有的列。
- **迁移只执行一次。** `migrate up` 不加锁，几个进程同时执行会互相冲突；放在流水线的一步或只有一个实例的 K8s Job 里，不要写进每个副本的启动命令。出错就停：PostgreSQL、SQLite、SQL Server 上失败的迁移整个回滚；MySQL、Oracle 的 DDL 自动提交，写了 `NoTransaction` 的文件在哪种数据库上都不回滚，这两种要先手工修好数据库再重新执行，见 [mmigrate：执行过程](../../mmigrate/README.md#执行过程)。
- **一个业务库连不上，先迁移其他库。** 有多个业务库或租户库时，`migrate status` 照样列出每个库，连不上的那行 `PENDING` 写 `error`，最后打印原因、退出码 1。`migrate up` 选中的库里有连不上的，就一个迁移都不执行：用 `--group`、`--conn` 选其他库先执行，如 `app migrate up --group business --conn shop_biz_01`，那个库恢复后再执行一次 `migrate up`。profile `saas` 的业务库登记在公共库里，公共库连不上时不知道有哪些业务库，要先修好它。
- **迁移要和正在运行的旧版本兼容。** 滚动更新时新旧两个版本同时在跑，迁移只能往前（[mmigrate：只能往前](../../mmigrate/README.md#只能往前)）。加列、加表可以先上（用 PostgreSQL 时，手写的 SQL 不要用 `SELECT *` 和 `RETURNING *`，加列后运行中的实例会短暂报错，见 [mdb：PostgreSQL](../../mdb/README.md#postgresql)）；删列、改名等旧版本都下线后，再在下一次部署里做。
- **缓存的结构变了要换 key。** 共用一个 Redis 时，新版本会读到旧版本写的缓存：加了字段或改了字段名，读出来是零值，也不报错，直到过期。发布前把 key 换掉（如 `product:1` 换成 `product:v2:1`）或者换 `cache.prefix`，见 [mcache：缓存的结构改了](../../mcache/README.md#缓存的结构改了)。
- **topic 和消费组每次部署都建。** 两个 `create` 已有的不动，可以每次执行。先建消费组再启动消费者，`auto_offset_reset: latest` 的消费组才不会漏掉启动前那段时间的消息。数据库做后端时，队列的表由迁移建，所以 `migrate up` 在前。
- **先看再做。** `migrate up --dry-run` 列出要执行的文件；`queue topic create --dry-run`、`queue consumer create --dry-run` 打印数据库后端要执行的 SQL，可以交给 DBA 执行。

### 逐个迁移业务库

有多个业务库或租户库时，`migrate up` 在第一个失败的库停下，后面的库都没执行。要让一个库的失败不耽误其他库，就按 `migrate status` 列出的连接逐个执行，最后汇总失败的：

```bash
#!/bin/sh
group=business                                # profile saas 的业务库；tenant-db 的租户库改成 tenant
app migrate up --group default || exit 1      # 先迁移公共库；消息队列用数据库时，再照这行执行 --group queue

failed=
for conn in $(app migrate status --group "$group" | awk -v p="$group." 'index($1, p) == 1 { print substr($1, length(p) + 1) }'); do
  app migrate up --group "$group" --conn "$conn" || failed="$failed $conn"
done

if [ -n "$failed" ]; then
  echo "migrations failed:$failed" >&2
  exit 1
fi
app migrate status --group "$group"           # 一个库都没查到时也以失败退出
```

每个库的失败原因在它自己那次 `migrate up` 的输出里。修好后整个重新执行：已经是最新的库只记一条 `mmigrate up to date`。全部成功后再更新 `serve` 和消费者，不然新代码会在没迁移的库上出错。脚本适用于每个库一个连接的项目，两个 profile 都是这样。

## 健康检查和关闭

| 地址 | 用途 |
| --- | --- |
| `GET /healthz` | 存活探针：进程活着就是 200 |
| `GET /readyz` | 就绪探针：Ping 启动时按配置打开的数据库和 Redis（配了才查），都通过是 200，否则 503 |

运行中按需打开的数据库不影响 `/readyz`，如 `--profile saas` 的业务库：其中一个连不上时，只有用它的租户的请求失败，实例仍然就绪。这些库的状态用 `migrate status --group business` 看，它逐个连接登记的业务库，连不上时报错并写明是哪个库；加 `--conn <库名>` 只看一个。另外按 HTTP 500 的数量和 `http` 通道的错误日志告警。

两个地址的响应里可能有内部地址，不要对公网开放，见 [app：健康检查](../../app/README.md#健康检查)。

- `serve` 收到 SIGTERM 后马上关掉监听、不再接新连接，等正在处理的请求完成，再关闭模块，两步一共最多 `http.shutdown_timeout`（默认 30s）。`/readyz` 不会先变成 503，负载均衡还没摘掉这个实例时发来的请求会连接失败，所以先让 K8s 等几秒再发 SIGTERM。镜像是 distroless，没有 shell 和 `sleep`，用 K8s 1.30 起的 `sleep` 动作：

  ```yaml
  spec:
    terminationGracePeriodSeconds: 45   # 比 preStop 的 5s 加 http.shutdown_timeout 的 30s 长，留出余量
    containers:
      - name: app
        lifecycle:
          preStop:
            sleep: {seconds: 5}
  ```

  `terminationGracePeriodSeconds` 默认也是 30s，和 `shutdown_timeout` 的默认值一样，不改时请求没处理完进程就被 SIGKILL。要么调大宽限时间，要么调小 `shutdown_timeout`。
- 有 SSE 这类一直不结束的响应时，处理器要自己监听退出信号，否则每次发布都等满 `shutdown_timeout` 再强制断开，退出码是 1，写法见 [app：长连接怎么退出](../../app/README.md#长连接怎么退出)。
- 消费者收到 SIGTERM 后不再取新消息，等正在处理的那条返回，再用最多 10s 提交处理到的位置，最后用 `http.shutdown_timeout` 关闭模块。mqueue 不强行中断处理函数，所以宽限时间要比 `handle_timeout + 10s + http.shutdown_timeout` 长，`handle_timeout` 取各消费组里最大的。没处理完的消息下次重新处理（至少一次），处理函数要能重复执行。
- `job run` 收到信号时取消任务的 ctx，任务应该尽快返回。
- `migrate up` 收到信号时把正在执行的迁移执行完、记好记录再停，不开始下一个。放在 K8s Job 里时，`terminationGracePeriodSeconds` 要比最慢的一个迁移长：宽限时间到了会被 SIGKILL 强杀，MySQL、Oracle 上正在执行的语句可能已经生效却没有记录，先核对再重新执行，见 [mmigrate：执行过程](../../mmigrate/README.md#执行过程)。Job 会自动重试，这时要先停掉它（`backoffLimit: 0` 可以不让它重试）。

## 多实例

| 要注意的 | 做法 |
| --- | --- |
| SQLite | 只能在一台机器上运行：把同一个持久卷挂到 `/app/runtime`，备份整个目录（包括 WAL 文件），不要放在网络文件系统上。同一台机器上可以有几个进程一起写，连接串里的 `_txlock=immediate` 让它们排队；写入多时换 MySQL 或 PostgreSQL |
| 进程内缓存（`memory` 驱动） | 只在一个进程里修改数据时才一致；多实例前把 `cache.bins` 里的 bin 改成 Redis，见[给已有的项目加缓存](../../cmd/drugox/README.md#给已有的项目加缓存)和 [mcache](../../mcache/README.md) |
| 消费者 | 并行度由 topic 的分区数决定，消费者进程比分区多没用；Kafka 和数据库后端规则相同 |
| 迁移 | 只从一个地方执行，见上 |
| 定时任务 | 一条定时规则只在一处启动；不能同时跑两份的任务自己加锁，K8s CronJob 可以设 `concurrencyPolicy: Forbid` |

## 新租户的库

每个租户一个库（配了 `database.tenant` 分组，如 `drugox new --profile tenant-db`）的项目，开通一个租户：

1. 建库：MySQL、SQL Server 上建一个库（SQL Server 要写排序规则，见[部署顺序](#部署顺序)），PostgreSQL 上建 schema，Oracle 上建用户，名字是 `tenant_<租户 ID>`。具体语句照项目 `README.md` 的“初始化和运行”一节改名字。
2. 在 `database.tenant` 下增加 `tenant_<租户 ID>` 连接，DSN 指向对应库或 schema。
3. 运行 `app migrate up --group tenant --conn tenant_<租户 ID>`。
4. 滚动重启所有常驻进程，让它们加载新配置：`serve` 的各个实例，以及每个 `queue consumer run`。`job run` 每次执行都重新读配置，不用重启，但要在配置更新后才执行。
5. 以上都完成后，才放开这个租户的请求和消息。还没加载新配置的进程不认识这个租户：HTTP 请求返回 400；消息处理返回项目 `internal/infra/idb` 的 `idb.ErrUnknownTenant`，被当作不会成功的错误，不重试，按消费组的 `on_exhausted` 直接进死信（`drop` 时丢弃）。进了死信的消息在重启后可以用 `queue dead-letter replay` 重新处理，见 [mqueue：死信](../../mqueue/README.md#死信)。

运行时可用 `Manager.AddConn` 在当前进程增加连接，其他实例需单独配置。见 [mdb：动态添加连接](../../mdb/README.md#动态添加连接)。

几家租户合用一个业务库（`drugox new --profile saas`）的项目，租户自己注册，不用逐个开通。现有的业务库快满时加一个业务库，顺序不能换：

1. 建库：SQLite 不用单独建；MySQL、SQL Server 上建一个库，PostgreSQL 上建 schema，Oracle 上建用户，名字自己定，如 `shop_biz_03`。具体语句在项目 `README.md` 的“加一个业务库”一节。
2. 执行 `app tenants database add shop_biz_03 --host db3.example.com --port 3306`，先不收新租户。地址换成实际值，SQLite 省略这两个参数。
3. 执行 `app migrate up --group business --conn shop_biz_03`，确认迁移成功。
4. 执行 `app tenants database open shop_biz_03`，允许分配新租户。

所有实例从公共库读取登记信息。使用相同的业务库凭据时，加库或加主机都不用重启。要用不同的账号，见[给业务库配单独的账号](../saas/08-database.md#给业务库配单独的账号)。第一次部署先执行 `app migrate up --group default`，建好公共库的表，再登记业务库。

新项目在公共库迁移 `000004` 中一次建好 `business_database` 表。旧项目已经执行过的迁移不会重跑。如果缺少 `host` 和 `port` 列，请在原项目中新增迁移补齐缺失的列，再按各业务库的实际地址填值。SQLite 也需要这两列，值可留空。

升级 SaaS 模板时，在 `database.business.default` 下按公共库的格式填写 `driver`、`dsn` 和连接池参数，移除旧的 `tenants.business`，保留 `tenants.default_time_zone`。网络数据库将默认库的地址、库名、账号、密码和驱动参数合并到 `.env` 中的 `DB_BUSINESS_DSN`。MySQL 使用 TCP DSN，PostgreSQL、SQL Server 和 Oracle 使用带端口的 URL，分别用 `search_path`、`database` 和 `alterSession` 指定业务库。SQLite 的 DSN 直接指向默认库的 `.db` 文件。在 `cmd/app/main.go` 的 `app.Options` 里设置 `PrepareConnections: idb.PrepareConnections`，并更新选库、注册和迁移读取的配置路径。同名库已经登记时以登记地址为准。移除对应的旧直连配置，执行 `app config check` 后部署新版程序。已有租户的 `tenant.db_name` 保持不变。原表里如果有 `connection_name`，新版不再读写该列。

每个业务库在 `business` 下有唯一连接名。已有租户仍使用原库，要换库见[把一家商家搬到另一个业务库](../saas/08-database.md#把一家商家搬到另一个业务库)。迁移同名库时，先安排数据同步，再[更换已有业务库的地址](../saas/08-database.md#更换已有业务库的地址)。除 SQLite 外，SaaS 模板默认每个进程的公共库池最多保留 50 条空闲连接，每个业务库池最多保留 25 条，空闲上限与打开上限相同。切换期间新旧池可能同时存在。每个进程、每个连接都有自己的 `max_open_conns`，加起来不能超过数据库的上限，算法和各数据库的默认上限见 [SaaS 教程：连接数怎么算](../saas/08-database.md#连接数怎么算)。

## 更换队列后端

把队列从数据库换成 Kafka（或者反过来）只改配置，但**不会搬消息**：原来的后端里没处理的消息、死信和消费进度都留在那里。直接改配置重启，`queue status` 看到的是新后端，积压和死信都是 0，不会提醒旧后端里还有没处理的消息。它们没有丢，把配置改回去还能处理。所以先在原来的后端上处理完，再换：

1. 停掉会发消息的进程：`serve`、发消息的定时任务和命令。消费者继续运行。
2. 执行 `queue status`，等每个消费组的 `LAG` 都是 0。处理函数自己也发消息时，全部是 0 才算完。
3. 处理死信，直到 `DEAD_LETTERS` 都是 0：`queue dead-letter show <消费组>` 看原因，修好后 `queue dead-letter replay <消费组> --all` 重放，不要的 `queue dead-letter skip <消费组> --all` 跳过。重放时处理函数可能又发了消息，最后再执行一次 `queue status`，两列都是 0 才往下做。换过以后死信命令也只看新后端。
4. 停掉消费者。
5. 改配置里队列连接的 `connection` 块。生产者的参数也要跟着改：Kafka 的 `acks`、`enable_idempotence`、`compression_type` 都必填，数据库没有这三项。topic、消费组和代码都不用动。用 `config check` 检查，漏改的会列出来。换成数据库时，还要有 `database` 段的 `queue` 分组和 `migrations/queue/` 里的建表迁移。
6. 按[部署顺序](#部署顺序)执行 `migrate up`、`queue topic create --all`、`queue consumer create --all`，再启动消费者和 `serve`。

项目根目录的 `.drugox.yaml` 里的 `queue` 也改成新的后端（`database` 或 `kafka`），之后 `drugox module new --with-queue` 才按新后端生成生产者的参数。

不能停下来等时，让两个后端并存一段时间：原来的连接在 `queue` 段里改名留着（如 `old`，只留 `topics` 和 `consumers`），`main` 换成新后端；模块的 `Consumers` 给 `old` 上的同一个消费组也注册同一个处理函数。新版本全部换上以后，等 `old` 那几行的 `LAG` 和 `DEAD_LETTERS` 都是 0（死信命令加 `--connection old`），再去掉这个连接。并存期间同一个 key 的消息分在两边，不保证先后顺序。

## 日常运维

| 要做什么 | 命令 |
| --- | --- |
| 看迁移执行到哪了 | `migrate status` |
| 看各消费组有没有积压和死信 | `queue status`，一个消费组一行 |
| 看各分区的消息积压 | `queue consumer lag` |
| 看、重放、跳过死信 | `queue dead-letter list`、`show`、`replay`、`skip`，见 [mqueue：死信](../../mqueue/README.md#死信) |
| 手工执行一次任务 | `job run <模块>:<任务>`，`job list` 列出所有任务 |
| 看注册了哪些模块和路由 | `module list`、`route list` |
| 查看生效的配置 | `config check` |

日志的输出、级别和格式在配置的 `log` 段：容器里通常打到控制台由平台收集；`file` 驱动写到 `runtime/logs/`，按大小切分、自动清理旧文件，见 [mlog](../../mlog/README.md)。用 `tenant` 段识别租户的请求（如 `--profile tenant-db` 的项目）和带租户的消息，日志都带着租户 ID（`x-tenant-id`）；任务的日志带着 `job=<任务名>`，可以按字段串起来查。
