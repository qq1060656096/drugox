# drugox 命令行

`drugox` 按选择的 profile 和运行能力生成 Go 项目，也能在已有项目中添加业务模块、创建 SQL 迁移文件。它不启动服务，也不执行迁移；这些操作由生成项目的 `cmd/app` 负责。

## 安装

使用 Go 1.27 或更高版本，从公开模块安装最新版 CLI。无需 GitHub 凭据，也不必为 drugox 设置 `GOPRIVATE`。

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

`@latest` 优先选择最新的正式版本；如果只有预发布版本，则选择最新的预发布版本。如果没有可用的版本标签，Go 会使用默认分支最新提交的伪版本。若要安装 `0.4.x` 分支，将 `@latest` 换成 `@0.4.x`。

确保 `GOBIN`（未设置时通常是 `$(go env GOPATH)/bin`）在 `PATH` 中，再查看安装的版本：

```bash
drugox version
```

`drugox -v`、`drugox --version` 输出一样。

### 命令补全

`drugox completion <shell>` 生成 bash、zsh、fish 或 powershell 的补全脚本，装上后按 Tab 能补全子命令和参数。zsh 在 `~/.zshrc` 的 `compinit` 之后加一行，重开终端生效：

```bash
source <(drugox completion zsh)
```

bash 用 `source <(drugox completion bash)`（要先装 bash-completion），fish 用 `drugox completion fish | source`。各个 shell 的详细用法见 `drugox completion <shell> --help`。

补全只对直接执行的 `drugox` 有效：在项目里用 `go tool drugox …` 执行时，shell 补全的是 `go` 命令，不会补全 drugox 的子命令。

## 创建项目

在想存放项目的目录运行：

```bash
drugox new myshop --mod-path example.com/myshop
```

这会在 `myshop/` 中生成项目。目标目录必须不存在或为空。`--mod-path` 指定新项目的 Go 模块路径。新项目默认依赖安装 CLI 时解析出的 drugox 版本，所以之后在项目里直接用 `drugox` 就行。`go.mod` 里还用 `tool` 指令记下了这个版本，全局的 `drugox` 换了版本或者没有装时，在项目里用 `go tool drugox` 运行；要依赖不同的版本，用 `--drugox-version`。生成后默认运行 `go mod tidy`；如需稍后手动整理依赖，可加 `--no-tidy`。

用下面的参数选择项目的运行能力，选择记在项目的 `.drugox.yaml` 里：

| 参数 | 可选值 | 默认 |
| --- | --- | --- |
| `--db` | `sqlite`：单机文件；`mysql`（8.0 及以上，要连 5.7 见生成的项目 `README.md` 的“准备”一节）、`postgres`、`sqlserver`、`oracle` | `sqlite` |
| `--cache` | `none`：不缓存；`memory`：进程内；`redis`：多个实例共享 | `none` |
| `--queue` | `none`；`database`：消息存在数据库里；`kafka` | `none` |

默认组合不需要任何外部服务；SQLite 驱动用 cgo，编译需要 C 编译器。用到 MySQL 等数据库、Redis 或 Kafka 时，项目里会生成 `docker-compose.yml`，由 `make up` 启动它们；PostgreSQL、Oracle 的租户库、业务库是同一个库里的 schema；Oracle 驱动也用 cgo，运行时还要装 Oracle Instant Client。除了 profile `hello` 的，每个项目都有一个业务库（`database.default.default`，应用的默认库），`module new` 生成的模块的表在里面；没有租户的参数，要多租户时选 profile：`tenant-db` 每个租户一个库，`saas` 多个租户合用几个业务库，按租户选库的 `internal/infra/idb` 只有它们带。生成时没选的缓存和消息队列以后可以再加，不用重新生成项目，见[给已有的项目加缓存](#给已有的项目加缓存)和[给已有的项目加消息队列](#给已有的项目加消息队列)。

用 `--profile` 选项目从哪里开始。一个 profile 是一份完整的项目，从空目录就能运行；drugox 只提供下面这几种起点，业务怎么做由项目自己决定。不写 `--profile` 时是 `empty`：没有业务模块的空项目，用 `module new` 加自己的模块。`hello` 是最小的项目：只有 HTTP、配置、日志和多语言，带一个示例接口 `GET /hello`，没有数据库、缓存和消息队列。`saas` 是 SaaS 项目的起点，带租户注册、登录、员工和角色、应用开通和商品。`wecom-bot` 是企业微信的智能机器人：收到问题后执行本机的 agent CLI（如 Codex），把它的回答发回去。其他的 profile 是图书示例，按表里的顺序从基础入门讲到多租户。查看列表：

```bash
drugox profile
```

```bash
drugox new library --profile standard-queue --mod-path example.com/library
```

profile 缺的能力会自动补上，指定了的以命令行为准，和 profile 冲突的参数会报错（比如 `--profile queue --queue none`）：

| profile | 主题 | 业务模块 | 核心能力 | 补上的能力 |
| --- | --- | --- | --- | --- |
| `empty` | 空项目 | 无 | 用 `module new` 加自己的模块 | 无 |
| `hello` | 最小的项目 | 问候（`hello`） | HTTP、配置、日志、多语言，不用数据库 | 无，也不接受 `--db`、`--cache`、`--queue` |
| `lite` | 基础入门 | 图书管理（`book`） | HTTP、CLI、CRUD、参数校验 | 无 |
| `queue` | 异步任务 | 图书管理（`book`）<br>批量导入（`bookimport`） | 异步消费、幂等、重试、死信 | `--queue database` |
| `standard` | 事务与并发 | 图书管理（`book`）<br>借阅管理（`lending`） | 数据库事务、并发控制 | 无 |
| `standard-queue` | 可靠事件 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | 事务发件箱、事件驱动、失败补偿 | `--queue database` |
| `tenant-db` | 多租户（多图书馆运营） | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | 独立数据库、租户识别、资源隔离 | `--queue database`，并带上租户库（每个租户一个库） |
| `saas` | SaaS 项目的起点：租户注册、登录、员工和角色、应用开通和商品 | 验证码（`verification`）<br>账号（`account`）<br>租户（`tenants`）<br>登录（`oauth`）<br>角色（`roles`）<br>员工（`employees`）<br>应用（`apps`）<br>商品（`goods`） | 一个公共库加多个业务库、注册、token、租户隔离 | 无，带上一个公共库和两个业务库 |
| `wecom-bot` | 企业微信机器人 | 机器人（`bot`） | 企业微信长连接，消费者执行 agent CLI、把回答发回去 | `--queue database` |

图书示例、`saas` 和 `wecom-bot` 的操作步骤写在生成项目的 `README.md` 里。`saas` 的每条命令都要有环境变量 `OAUTH_SIGNING_SECRET`，用 SQLite 时也要先 `cp .env.example .env`。带队列的 profile 把 HTTP 服务和消费者分成两个进程：`make run` 不消费消息，要另开一个终端运行 `make consumer`。`wecom-bot` 的模块没有 HTTP 接口，收问题的是 `go run ./cmd/app bot run`，要在 `.env` 里填好机器人的 BotID 和 Secret；从头做一遍见[教程第 9 章](../../docs/tutorial/09-wecom-bot.md)。`.drugox.yaml` 的 `profile` 只记录项目是用哪个 profile 生成的，以后 `module new` 只按 `db` 和 `queue` 检查能用哪些功能。

`hello` 没有数据库、缓存和消息队列，和别的 profile 有几处不同：`--db`、`--cache`、`--queue` 一个都不能写，`.drugox.yaml` 里记的是 `db: none`；项目的 `go.mod` 没有 `tool` 指令，项目里没有 `go tool drugox`，`module new`、`migrate new` 也不能用（见[添加模块和迁移](#添加模块和迁移)）。模块要手写，照 `internal/module/hello`；要用数据库时从 `empty` 或别的带数据库的 profile 开始。

### 只要部分自带命令

生成的应用默认有全部自带命令（`serve`、`migrate`、`queue` 等）。只用任务和命令、不希望应用暴露别的命令时，用 `--commands` 列出要留下的，或者用 `--no-commands` 一个都不留：

```bash
drugox new report --mod-path example.com/report --commands job,version
drugox new agent --mod-path example.com/agent --no-commands
```

- `--commands` 只接受真实的自带命令名：`serve`、`lang`、`config`、`module`、`route`、`job`、`migrate`、`queue`、`version`、`completion`，用逗号分隔；`help` 总是有。列表写进 `cmd/app/main.go` 的 `BuiltinCommands`（见 [app](../../app/README.md#只挂需要的自带命令)），只记在这一个地方。两个参数不能一起用，而且只能配 `empty`：只有空项目能选自带命令，别的 profile 挂哪些已经写在各自的 `cmd/app/main.go` 里，和它们一起用会报错。
- 发布的程序（`make build`、`make docker-build`）只有列出的自带命令，模块的命令都在。`make init`、`make lang`、`make consumer` 等开发、运维用的目标带 `-tags drugox_app_all_commands` 编译，自带命令都有；`make build-ops` 编译这样的程序 `bin/<项目名>-ops`，部署时执行迁移等用。
- 没有 `serve` 时项目没有 HTTP 服务：没有 `make run`、`.air.toml`、`http` 配置段，Dockerfile 没有默认命令，`module new` 也不生成 HTTP 接口。

如果要测试对 **drugox 源码**的修改，可改在 drugox 仓库根目录运行以下命令。此时生成项目的 `go.mod` 会引用当前本地目录，而不是下载公开版本：

```bash
go run ./cmd/drugox new ../myshop --mod-path example.com/myshop --replace "$PWD"
```

### 给已有的项目加缓存

项目生成时没选缓存（`.drugox.yaml` 里是 `cache: none`）也带着缓存的配置：`config/config.yaml` 里 bin `default` 的驱动是 `"null"`，什么都不存。后来有模块要缓存时，不用重新生成项目，在项目根目录执行：

```bash
drugox cache add memory
```

`memory` 是进程内缓存，只有一个进程读写被缓存的数据时用；多个实例，或者 HTTP 服务之外还有消费者、任务在改同样的数据时写 `redis`。它把项目补成 `drugox new` 带 `--cache` 时会生成的样子：

| 文件 | 改什么 |
| --- | --- |
| `config/config.yaml` | `cache.bins` 里 bin 的驱动：`"null"` 换成 `memory` 或 `redis`；`redis` 还加上 `redis:` 段（客户端 `default`） |
| `.env.example` | 只有 `redis`：`REDIS_ADDR`、`REDIS_PASSWORD` 和开发用的端口 |
| `docker-compose.yml`、`Makefile` | 只有 `redis`：开发环境的 Redis 服务；项目原来不用别的服务时，新建 `docker-compose.yml`，`Makefile` 加上 `up`、`down` 目标 |
| `AGENTS.md`、`README.md` | 讲缓存和启动步骤的几行 |
| `.drugox.yaml` | `cache: none` 改成 `cache: memory` 或 `cache: redis` |

它只让缓存能用，不改任何模块：生成的模块和示例模块都直接读库，哪个模块要缓存，就在它的 `data` 包里做：`Boot` 把 `a.Cache.Bin("default")` 交给需要缓存的仓储构造函数，仓储自己读缓存，并在修改和删除后删掉对应的 key；别的层和别的模块不知道有缓存。读写的写法见 [mcache](../../mcache/README.md)。

改过的文件怎么处理和 `queue add` 一样（你的修改都留着，定不了位置的打印出来由你手工做，可以重复执行），见下一节；先看会改什么用 `--dry-run`。执行完照它打印的下一步做：`.env.example` 加了变量时把它们抄进 `.env`，用 Redis 时先 `make up`。

它只给没有缓存的项目加：有没有缓存看 `.drugox.yaml` 的 `cache`，是 `none`（或者没写这一行）才加；项目没有数据库（profile `hello`）时也不能用。已经用 `memory` 的项目要换成 Redis 时手工改：把 bin 的驱动改成下面这样，`REDIS_ADDR` 写在 `.env` 里，开发环境要的 `docker-compose.yml`、`Makefile` 的 `up`、`down` 目标和 `.env.example` 里 Redis 的几行，从用同样的参数加上 `--cache redis` 生成的参照项目里搬过来，最后把 `.drugox.yaml` 的 `cache` 改成 `redis`：

```yaml
redis:
  default:
    addrs: ["${REDIS_ADDR}"]    # 一个地址是单机，多个地址是集群
    password: "${REDIS_PASSWORD:-}"

cache:
  bins:
    default:
      driver: redis
      connection: default       # 用哪个 redis 客户端
      ttl: 10m
```

### 给已有的项目加消息队列

项目生成时没选队列（`.drugox.yaml` 里是 `queue: none`），后来要用 `module new --with-queue`、`--consume` 时，不用重新生成项目，在项目根目录执行：

```bash
drugox queue add database
```

`database` 是把消息存在数据库里，不用别的服务；要用 Kafka 时写 `kafka`。它把项目补成 `drugox new` 带 `--queue` 时会生成的样子，原有的模块、模块的迁移和业务库都不动（数据库队列用自己的库，和业务库分开）：

| 文件 | 加什么 |
| --- | --- |
| `config/config.yaml` | 文件末尾的 `queue:` 段（连接 `main`）；数据库队列还有 `database` 段里的 `queue` 分组 |
| `migrations/queue/` | 队列的建表迁移，只有数据库队列有；各项目的文件名一样，可以[共用一个队列库](../../mqueue/README.md#多个应用共用一个后端) |
| `Makefile` | `init` 里建 topic、建消费组的两行，和 `consumer` 目标 |
| `.env.example` | SQLite 以外的数据库队列有 `DB_QUEUE_DSN`；Kafka 有 `KAFKA_BOOTSTRAP_SERVERS` |
| `docker-compose.yml` | 只有 Kafka：开发环境的 Kafka 服务 |
| `AGENTS.md`、`README.md`、`docs/agent/` | 讲队列的部分 |
| `.drugox.yaml` | `queue: none` 改成 `queue: database` 或 `queue: kafka` |

改过的文件也能用，你的修改都留着：它把项目的 profile 按没有队列和有队列各生成一遍，两份的差别就是要加的东西；一处修改只在它前后的行还是 drugox 生成的样子时才做，顶层的配置段和 Makefile 的目标在前后的行变了时加在文件末尾。定不了位置的修改会打印出来，由你手工做：加在哪一行后面，`-` 是要删的行，`+` 是要加的行；说明文档（`.md`）只报有几处没改。手工做完再执行一遍也没关系，已经有的不会再加一遍。先看会改什么用 `--dry-run`。

它只给没有队列的项目加，不能把数据库队列换成 Kafka；项目没有数据库（profile `hello`）时也不能用。执行完照它打印的下一步做：

```bash
make init
drugox module new order --with-queue
make init
```

第一遍 `make init` 执行队列的迁移，第二遍执行新模块的迁移并建它的 topic 和消费组；`.env.example` 加了变量时先把它们抄进 `.env`，用 Kafka 时先 `make up`。之后 HTTP 服务和消费者是两个进程：`make run` 不消费消息，另开一个终端运行 `make consumer`。

## 添加模块和迁移

以下命令在**生成项目的根目录**运行，即包含项目 `go.mod` 的目录。项目要有数据库：profile `hello` 的项目没有（`.drugox.yaml` 里 `db: none`），`module new`、`module resource add`、`migrate new` 都会拒绝，并提示用 `--profile empty` 或别的带数据库的 profile 生成项目。

```bash
drugox module new order_item
drugox module new order --with-queue --with-job
```

`module new` 从样板 `product` 生成 `internal/module/<名字>/`：一张表，HTTP 增删改查和分页、命令行、校验、翻译和测试。各层的命名照 Kratos：以 `order_item` 为例，`data` 有仓储 `orderItemRepo`（`NewOrderItemRepo`，方法 `Save`、`Update`、`FindByID`、`List`、`Delete`），`biz` 有业务对象 `OrderItem`、`OrderItemRepo` 接口和 `OrderItemUsecase`，`service` 有 `OrderItemService`。各层的类型：`service` 的方法收 Input、返回 Output，如 `CreateOrderItem(ctx, *CreateOrderItemInput) (*OrderItemOutput, error)`；usecase 的同名方法收 Params、返回业务对象，如 `CreateOrderItem(ctx, CreateOrderItemParams) (*OrderItem, error)`，校验和默认值在 `biz`；仓储收发业务对象。用参数在上面加功能，参数可以组合：

| 参数 | 中文名称 | 加上的功能 | 项目要有 |
| --- | --- | --- | --- |
| `--with-queue` | 消息队列 | 新建后把事件发到 topic `<名字>.created`（生产者），消费组 `<名字>.audit` 处理它（消费者），失败时重试，次数用完进死信 `<名字>.audit.dlq` | 消息队列（`--queue database` 或 `kafka`） |
| `--with-job` | 后台任务 | 注册任务 `<名字>:purge_inactive`，用 `job run` 执行，每批 500 条删除停用超过 30 天的记录 | 无 |

生成的模块不分租户：表在应用的默认库里（`database.default.default`），仓储通过 `mdb.Default.DB(ctx)` 取得当前句柄，直接读写库，不用缓存；数据层的测试用项目的 `internal/infra/idbtest` 建临时库、执行迁移。项目和模块都没有租户的参数：要每个租户一个库的项目从 `--profile tenant-db` 开始，要多个租户合用几个业务库、带注册登录的从 `--profile saas` 开始，只有它们带着按租户选库的 `internal/infra/idb`。在这两种项目里生成的模块也不分租户，表在共享业务库（`saas` 叫公共库）里，要分租户时手工改，步骤见[教程第 6 章](../../docs/tutorial/06-multitenancy.md)（`tenant-db`）、[从零做一个 SaaS 第 5 章](../../docs/saas/05-module.md)（`saas`）和项目 `internal/infra/idb` 的包文档。

只要一个消费者时用 `--consume`，后面是要消费的 topic，如老系统写在已有 Kafka 里的，或者同一个项目里别的模块发的：

```bash
drugox module new receipt --consume mall.order.confirm_due
```

它从同一个样板里只留下消费者，没有表、迁移、HTTP 接口、命令行和生产者，所以不能和上面两个参数、`--plural` 一起用；项目要有消息队列。生成的消费组 `receipt.consumer` 把消息解码成 `service/event.go` 的 `ReceiptEvent` 并检查，再交给 `HandleReceipt`，收到消息后要做的事写在那里。`ReceiptEvent` 只有一个 `id`，类型看 topic 是谁发的：`--consume order.created` 这样、本项目里 `--with-queue` 的模块发的新建事件，`id` 和发的一边一样是数字（`uint64`，消息是 `{"id":1}`）；别的 topic 按字符串（`{"id":"1"}`）。两边的类型不一样时每条消息都解码失败、直接进死信，积压却是 0，所以命令的输出里会提醒你对照一条实际的消息核对字段。空的、无法解码的、没通过检查的消息，以及处理时返回 `ErrRejected` 的，直接进死信 `receipt.consumer.dlq`；其他错误原地重试，次数用完后进死信。命令不连接队列：topic 已经存在时，照 `queue topic list <topic>` 列出的填配置里的 `partitions` 和 `retention`。从头做一遍见[教程第 8 章](../../docs/tutorial/08-existing-kafka.md)。

`--with-queue` 的模块，收到事件后要做的事写在 `service/event.go` 里，如 `HandleOrderCreated`。事件在记录保存之后才发：发送失败时记录已经保存，请求却报错；两件事都要成功时用发件箱，做法见 profile `standard-queue`。`--with-job` 的任务用 `job run` 执行一次，定时执行交给 crontab 或 K8s CronJob，见 [mjob](../../mjob/README.md)。

模块已经有了、后来要再加一张表的增删改查时，见[给已有的模块加一个资源](#给已有的模块加一个资源)；要再处理一个 topic 的消息时，见[给已有的模块加消费处理](#给已有的模块加消费处理)；要再发一种事件时没有命令，手工加，见[给已有的模块加事件](#给已有的模块加事件)。

生成的模块不检查重名：同样的 `create` 执行两次，得到两条 ID 不同的记录。要唯一时，在迁移里加唯一索引，并在 `biz` 里保存前先查一遍，写法见 profile `lite` 里图书的 ISBN。

它把建表迁移（按 `.drugox.yaml` 的 `db` 选 SQLite、MySQL、PostgreSQL、SQL Server 或 Oracle 的那份，文件名如 `000001_<日期>_create_order_items.order_item.mysql.sql`）接在 `migrations/default/` 已有的迁移后面；并在 `cmd/app/main.go` 的 `Modules` 中注册模块（`--no-register` 不注册）。它需要的信息都从项目里读：`go.mod` 的模块路径、`.drugox.yaml`，以及 `config/config.yaml` 的数据库分组 `default` 和缓存 bin `default`；缺了哪一项会说明怎么补。项目用 `drugox new --commands` 只留了部分自带命令时，它按 `cmd/app/main.go` 的 `BuiltinCommands` 生成：没有 `serve` 时不生成 HTTP 接口（`entry/http.go` 和模块的 `Routes`），`--with-job` 要求列表里有 `job`，`--with-queue`、`--consume` 要求有 `queue`。

`--with-queue`、`--consume` 把 topic、生产者和消费组加进 `config/config.yaml` 的队列连接 `main`（`--consume` 没有生产者，topic 已经在配置里时不再加）：已有的列表接在后面，没有的键加在连接的最后，原有的内容和注释不动。和已有的名字重名时报错；配置的写法没法自动加时（如列表写成 `[...]`）照常生成模块，打印要手工加的内容。应用实际用的配置不在 `config/config.yaml` 时（如按环境分了几份、放在配置中心），加 `--no-save-config`：不改也不检查这个文件，改为打印要加的内容；`.drugox.yaml` 照样检查。除此之外它不改配置，也从不改其他模块和已有迁移。名字只能用小写字母、数字和下划线，不能和已有模块、应用自带的命令或配置段重名。文件先写进 `.drugox/tmp/`，最后一起放到位；中途被打断时，下次运行会先清掉上次留下的模块目录、迁移和对 `main.go`、`config/config.yaml` 的改动，再重新生成。

模块名、注册和配置的几种写法：

```bash
drugox module new order_item                            # 多个单词用下划线：表和路由是 order_items
drugox module new person --plural people                # 不规则的复数：表和路由是 people
drugox module new audit --no-register                   # 不改 main.go，只打印要加的 import 和 audit.Module()
drugox module new order --with-queue --no-save-config   # 不改 config/config.yaml，只打印要加的队列配置
drugox module new order --with-queue --dry-run          # 什么都不改，只打印会生成的文件和会做的修改
```

`drugox` 的版本要和项目依赖的一致，`module new`、`module resource add`、`module consumer add`、`cache add`、`queue add` 发现不一致时会报错，并提示改用 `go tool drugox`，它的版本由项目的 `go.mod` 固定。

```bash
drugox migrate new order_item add_status
```

这只会创建空 SQL 文件，不会连接数据库：放在已经有这个模块的迁移的分组（多库多租户的模块是 `migrations/tenant/`），都没有时放在 `migrations/default/`。默认文件名以 `.order_item._.sql` 结尾，适用于所有驱动。用 `--group` 指定数据库分组；需要为不同驱动分别写 SQL 时，可重复传 `--driver`，如 `--driver mysql --driver sqlite`。填好 SQL 后运行 `make init`（或 `go run ./cmd/app migrate up`；`cmd/app/main.go` 的 `BuiltinCommands` 没列 `migrate` 时加上 `-tags drugox_app_all_commands`，这个构建标签会挂上它）。

### 换主键类型

生成的模块主键是数据库自增的 `uint64`，命令没有换类型的参数，要手工改。刚生成、迁移还没执行时就改，下面以模块 `post` 为例。

**改成字符串**（UUID、cuid 等），逐处改：

| 位置 | 改什么 |
| --- | --- |
| 建表迁移 | `id` 列去掉自增：SQLite、PostgreSQL 是 `VARCHAR(36) PRIMARY KEY`，MySQL 是 `VARCHAR(36) NOT NULL`，SQL Server 是 `NVARCHAR(36) PRIMARY KEY`，Oracle 是 `VARCHAR2(36) PRIMARY KEY` |
| `biz/post.go` | `Post`、`UpdatePostParams` 的 `ID`，`PostRepo` 的 `FindByID`、`Delete`，用例的 `GetPost`、`DeletePost` |
| `biz/biztest/repo.go` | `items` 的键，`FindByID`、`Delete` 和 `SetUpdatedAt`（用了 `--with-job` 时）的参数；`Save` 里改成 `c.ID = strconv.FormatUint(r.nextID, 10)` |
| `data/post.go` | `record.ID`，`FindByID`、`Delete`、`find` 的参数，`PurgeInactive` 的 `ids`（用了 `--with-job` 时），错误信息里的 `%d` 改成 `%s`；`Save` 里在插入前给 `rec.ID` 赋值，如标准库的 `uuid.NewV7().String()` |
| `service/post.go` | `UpdatePostInput`、`PostOutput` 的 `ID`，`GetPost`、`DeletePost` 的参数 |
| `service/event.go` | 用了 `--with-queue` 时：`PostCreatedEvent` 的 `ID`，消息的 `Key` 直接用 `p.ID`，错误信息里的 `%d` 改成 `%s` |
| `entry/http.go`、`entry/cmd.go` | `parseID` 和 `get` 命令不再用 `strconv.ParseUint`，改成检查 ID 的格式和长度，不对时照样返回 `Invalid ID`；`Location` 头直接用 `out.ID` |
| 各层的 `_test.go` | 写死的 `1`、`uint64(3)` 改成 `"1"`、`"3"`；`entry` 里“ID 不合法”的用例换成新格式下不合法的 ID |

- 改完执行 `go vet ./...` 和 `go test ./...`。漏改的多数编译不过，`assert.Equal(t, uint64(3), out.ID)` 这样的要到运行测试才失败。
- **查询和删除必须写成 `Where("id = ?", id)`**，生成的代码就是这样。写成 `First(&rec, id)`、`Delete(&record{}, id)` 时，`id` 是字符串也能编译，GORM 却把它当作 SQL 条件拼进语句，从路径传进来的 ID 就能注入 SQL。
- 列表按 `id DESC` 排，新的在前。UUID v7 按生成的先后递增，不用改；换成 UUID v4、cuid 等不递增的 ID 时，改成 `created_at DESC, id DESC`，并给 `created_at` 加索引。

**还是整数，由应用分配**（雪花算法等）：类型不变，迁移里去掉自增，在 `data` 的 `Save` 里给 `rec.ID` 赋值。这样的 ID 会超过 2^53，JavaScript 的数字存不下，浏览器读到的末几位是错的，所以在 `service` 的 `PostOutput` 里输出成字符串：

```go
ID uint64 `json:"id,string"` // {"id":"1885962205962174465"}
```

路径里的 ID 不用改。别的接口在请求体里收这种 ID 时，那个字段也写 `json:",string"`。

### 给已有的模块加一个资源

模块已经在用了，后来要在它里面再加一张表和它的增删改查，如给订单模块 `order` 加订单明细 `order_item`：

```bash
drugox module resource add order order_item
drugox module resource add staff person --plural people   # 不规则的复数：表和路由是 people
drugox module resource add order order_item --dry-run     # 什么都不改，只打印会新建和修改的文件
```

前一个名字是已有的模块，后一个是新资源。和这个模块关系不大的资源，单独放一个模块更简单，用 `drugox module new <资源>`。参数只有两个，没有 `--with-queue`、`--with-job`：

| 参数 | 写什么 |
| --- | --- |
| `--plural` | 资源名的复数，用在表名和路由里。不写时按英文规则生成，如 `order_item` 是 `order_items`、`category` 是 `categories` |
| `--dry-run` | 什么都不改，只打印会新建和修改的文件 |

代码和 `module new order_item` 生成的来自同一份样板，只是加在已有的模块 `internal/module/order/` 里，文件名带上资源名：

| 文件 | 加上什么 |
| --- | --- |
| `biz/order_item.go` | 业务对象 `OrderItem`、`OrderItemRepo` 接口、`OrderItemUsecase` 和错误 `ErrOrderItemNotFound`，校验和默认值在这里 |
| `biz/biztest/order_item.go` | 测试用的内存仓储 `OrderItemRepo` |
| `data/order_item.go` | 仓储 `NewOrderItemRepo`，表 `order_items` 的一行是 `orderItemRecord` |
| `service/order_item.go` | `OrderItemService` 和它的 Input、Output |
| `entry/order_item_http.go` | `OrderItemHTTP`：`/order_items` 的增删改查和分页。应用没有 `serve` 命令（`cmd/app/main.go` 的 `BuiltinCommands`）时不生成 |
| `entry/order_item_cmd.go` | `OrderItemCommand`：命令 `order_item create`、`get`、`list`，和各个模块的命令并列，不挂在 `order` 下面 |
| 以上各个文件的 `_test.go` | 测试 |
| `migrations/default/` | 建表迁移，如 `000002_<日期>_create_order_items.order.sqlite.sql`：接在模块的迁移后面，放在它们所在的分组（模块还没有迁移时是 `default`），文件名里的模块是 `order` |
| `translations/zh-CN.toml` | 这个文件还没有的译文 |
| `module.go` | 四处：变量 `orderItemSvc`、在 `Boot` 里创建它、在 `Routes` 里注册路由、在 `Commands` 返回的列表里加上命令 |

在 `drugox new shop` 生成的项目里先 `drugox module new order`，再执行第一条命令，输出是（界面语言是 `zh-CN` 时）：

```text
已给模块 order 加上资源 order_item
新建的文件：
  internal/module/order/biz/order_item.go
  internal/module/order/biz/order_item_test.go
  internal/module/order/biz/biztest/order_item.go
  internal/module/order/biz/biztest/order_item_test.go
  internal/module/order/data/order_item.go
  internal/module/order/data/order_item_test.go
  internal/module/order/service/order_item.go
  internal/module/order/service/order_item_test.go
  internal/module/order/entry/order_item_http.go
  internal/module/order/entry/order_item_http_test.go
  internal/module/order/entry/order_item_cmd.go
  internal/module/order/entry/order_item_cmd_test.go
  migrations/default/000002_20261225_create_order_items.order.sqlite.sql
修改的文件：
  internal/module/order/module.go

下一步：
  make init      # 执行新的迁移
  go test ./internal/module/order/...
  go run ./cmd/app order_item create --name test
  curl 'localhost:8080/order_items?page=1&size=20'   # 在另一个终端运行 make run 时；列表用 page（从 1 开始）和 size（默认 20，最多 100）分页
  然后修改 biz、data、service 和迁移里的字段；迁移执行过之后，用 drugox migrate new order <名字> 新增迁移
  和模块 order 关系不大的资源，单独放一个模块更简单：用 drugox module new 生成
```

- **只加不改**：已有的代码、注释和迁移都留着，`cmd/app/main.go` 和 `config/config.yaml` 也不动。`module.go` 里只插入：`Routes` 的函数体、`Commands` 的列表原来写在一行时拆成几行，原有的内容不变。要新建的文件、要加的名字或者同名的迁移已经有了时（如同一个资源加第二次）报错，什么都不改。
- **名字的规则**：模块可能已经用了的名字带上资源名，如 `ErrOrderItemNotFound`、`OrderItemStatusActive`、`OrderItemHTTP`、`OrderItemCommand`、`orderItemRecord`、`orderItemHTTPError`，所以新资源有自己的错误和处理错误的函数，不和模块原有的共用。和业务无关的工具（`parseID`、`queryInt`、`printJSON`、`decode` 等）模块已经有时用它的，不再加一份；还没有的 `service/imports_test.go`、各层的 `doc.go` 一起补上。错误信息的前缀是资源名，如 `order_item: not found`。
- **`module.go` 接不上时**：`module.go` 不是通常的写法、定不了位置时（如 `Boot` 不是直接写在 `app.Module{...}` 里的函数），文件照样新建，`module.go` 不动，要加的几行打印出来，由你手工加；加之前新资源的命令和路由不能用。原有的路由写在 `r.Group` 里、注册在 `r.With(...)` 上时也这样：加在 `Routes` 最外层的新路由会漏掉那里的中间件（如登录检查），由你决定加在哪。`r.Use` 写在 `Routes` 最外层时照常自动加，新路由也带着它。
- **加不了的模块**：报错并说明原因，什么都不改。分租户的模块（profile `tenant-db` 的模块、profile `saas` 的 `goods`、`account`、`apps`、`roles`、`employees`）；没有自己的表的模块（没有 `biz` 或 `data` 包，如 `module new --consume` 生成的）；不是 `module new` 生成的那种写法的模块（`data` 包没有 `now`，如 profile `saas` 别的模块，或者模块已有的共用工具和样板的参数、返回类型不一样）；迁移分在几个分组的模块；没有 `translations/zh-CN.toml` 的模块。图书示例的 `book`、`lending`、`notice`（`tenant-db` 的除外）可以加。项目没有数据库（profile `hello`）时不能用。
- **资源名**：只能用小写字母、数字和下划线，不能和这个模块同名，也不能和项目里别的模块同名：命令名会重。
- 加完后照打印的下一步做：`make init` 执行新的迁移，再改 `biz`、`data`、`service` 和迁移里的字段；提交前运行 `make check`。

### 给已有的模块加消费处理

模块已经在用了，后来要处理一个 topic 的消息，如别的模块发的事件，或者老系统写在 Kafka 里的消息：

```bash
drugox module consumer add book --connection main --topic order.created --group book.stats
drugox module consumer add book --connection main --topic order.created --group book.stats --dry-run   # 什么都不改，只打印会做的事
```

三个参数都必填，缺了哪个会一次报全：

| 参数 | 写什么 |
| --- | --- |
| `--connection` | `config/config.yaml` 的 `queue` 段里 topic 所在的连接，生成的项目里是 `main`。连接要先在配置里有，写错时报错，列出已有的连接，并给出可以拷贝的新连接的配置 |
| `--topic` | 要消费的 topic |
| `--group` | 消费组，一般叫 `<模块>.<用途>`，如 `book.stats`。上线后不要改名，改名相当于换一个新的消费组 |

代码和 `module new --consume` 生成的一样，只是加在已有的模块里，名字按 topic 起（`order.created` 是 `OrderCreated`）：

| 文件 | 加上什么 |
| --- | --- |
| `entry/consumer.go` | 方法 `OrderCreated`：解码消息，调用 service。模块原来没有消费者时，连同 `Consumer`、`NewConsumer`、`consumeError` 新建这个文件 |
| `service/event.go` | 消息的类型 `OrderCreatedEvent` 和 `HandleOrderCreated`，收到消息后要做的事写在这里 |
| `module.go` | 常量 `connection`、`groupOrderCreated`，在 `Consumers` 里把消费组交给处理函数。模块已经在用别的连接时，连接的常量名带上连接名，如 `connectionEvents` |
| `entry/consumer_test.go`、`service/event_test.go` | 两个方法的测试 |
| `config/config.yaml` | `--connection` 的连接下的 topic、消费组和它的死信 topic |

- **只加不改**：已有的代码和注释都留着。唯一会加进已有函数里的，是模块自己的 `consumeError` 还没有判断 `service.ErrRejected` 时补上这一条。要加的名字模块里已经有了（如已经处理过这个 topic）时报错，什么都不改。
- **消费组已经在配置里**：比如先用 `go run ./cmd/app queue consumer create group3 --connection main --topic topic2 --auto-offset-reset earliest --save-config` 建好了，这时执行 `module consumer add book --connection main --topic topic2 --group group3` 只补处理函数，配置不动。消费组要正好只订阅这个 topic：订阅了几个时，处理函数会收到所有这些 topic 的消息，要手工写成按 `msg.Topic` 分开解码。
- **由哪个 service 处理**：模块已经有消费者时用同一个，否则用 `Module` 函数里的 `var svc *service.BookService`。`Module` 里有几个 service 变量时（如用 `module resource add` 加过资源的模块），其中正好有一个是和模块同名的 `BookService` 就用它，照样自动注册。`Module` 里没有变量放着要用的 service 时（如 profile `saas` 的 `goods`、`tenants`），代码照样生成，要加进 `module.go` 的几行打印出来，由你手工加；`service` 包里没有合适的 service 时，新建一个和模块同名的。
- **消息的 `id`**：按数字还是字符串解码，规则和 `module new --consume` 一样，见[添加模块和迁移](#添加模块和迁移)。
- **`--no-save-config`**：不改也不检查 `config/config.yaml`，改为打印要加的配置。
- 这个命令不连接队列。加完后执行 `make init` 建出 topic 和消费组；topic 可能是别的系统在 Kafka 上建的时候，照命令打印的下一步按名字建。

### 给已有的模块加事件

模块已经在用了，后来要在某件事发生后再发一条消息，比如订单模块原来只发 `order.created`，现在付款后还要发 `order.paid`，由一个新的消费组 `order.points` 给买家加积分。`module new` 只在生成模块时加队列，已有的模块手工加，要动的就是 `--with-queue` 生成的那几处。其中消费的一半（下面的第 4、5 步，和配置里的消费组）也可以用上一节的命令加，再把事件的字段改成一样。项目要有消息队列，没有时先[给已有的项目加消息队列](#给已有的项目加消息队列)。

下面的名字照 `--with-queue` 生成的代码写；模块原来没有队列时，文件和函数还没有，先生成一个参照模块（`drugox module new order_ref --no-register --with-queue --no-save-config`，不注册、不改配置，要加的配置打印出来），把对应的文件抄过来再改名，用完删掉 `internal/module/order_ref` 和它的迁移文件。

1. **配置**，`config/config.yaml` 队列连接 `main` 下面各加一项，写法照已有的那几项：

   | 加在哪 | 加什么 | 什么时候不用加 |
   | --- | --- | --- |
   | `topics` | 新事件的 topic `order.paid`；消费组要进死信时还有它的死信 topic `order.points.dlq` | — |
   | `producers` | 生产者 `order` | 模块已经有生产者：一个生产者可以发到这个连接上的任何 topic |
   | `consumers` | 消费组 `order.points`，`topics: [order.paid]`，死信写 `dead_letter_topic: order.points.dlq`、`dead_letter_group_id: order.points.dead-letter` | 只是让已有的消费组多处理一种事件时：在它的 `topics` 里加上新 topic，处理函数里按 `msg.Topic` 分开 |

   名字的规则：topic 是 `<模块>.<事件>`（过去式），消费组是 `<模块>.<用途>`，死信 topic 是 `<消费组>.dlq`，读死信的消费组是 `<消费组>.dead-letter`。处理逻辑属于别的模块时，消费组和下面第 4、5 步的消费者放在那个模块里，名字用它的模块名。

2. **事件和发送**，`service/event.go`：加事件类型 `OrderPaidEvent`（消息的格式，字段带 `json` 和 `validate` 标签）和发送它的 `publishPaid`，照 `OrderCreatedEvent`、`publishCreated` 写，key 用记录 ID；再加处理它的 `HandleOrderPaid`，收到事件后要做的事写在这里，要能重复执行，见 [mqueue：重复和幂等](../../mqueue/README.md#重复和幂等)。发到哪个 topic 由 `WithEvents` 传进来：新事件要多传一个 topic，给 `WithEvents` 加一个参数、`OrderService` 加一个字段。

3. **在哪发**：在发生这件事的那个 service 方法里（这里是付款的方法），保存成功之后调用 `publishPaid`。

4. **消费者**，`entry/consumer.go`：给 `Consumer` 加方法 `OrderPaid`，照 `OrderCreated` 写：解码成 `service.OrderPaidEvent`，调用 `HandleOrderPaid`，用 `consumeError` 转换错误。一个消费组一个方法。

5. **注册**，`module.go`：常量里加 `topicPaid = "order.paid"`、`groupPoints = "order.points"`，值和配置里的一样；`Boot` 里把新 topic 交给 `service.WithEvents`；`Consumers` 返回的列表里加一项 `{Connection: connection, GroupID: groupPoints, Handler: c.OrderPaid}`。配置里的消费组没有在代码里注册处理函数，或者反过来，应用启动时报错。

6. **建出来**：`make init`（即 `queue topic create --all`、`queue consumer create --all`）建出新的 topic，给新消费组定下起始位置，已有的不动；部署时也是先执行这两条再启动。测试照 `service/event_test.go`、`entry/consumer_test.go` 各加一个。

新消费组订阅的是早就有消息的 topic 时（比如给 `order.created` 再加一个消费组），想清楚要不要处理以前的消息：`auto_offset_reset: earliest` 把还保留着的历史消息都处理一遍，`latest` 只处理建消费组之后的。位置在 `queue consumer create` 时定下，之后再改这一项不起作用。

生成的项目里 `docs/agent/module-queue.md` 是给 AI 编程助手看的同一件事，列了从参照模块逐项搬什么；交给助手做时让它照那份做。

## 预演

会改东西的命令都可以加 `--dry-run`：什么都不改，只打印会做什么；检查和报错和真正执行时一样，可以在脚本里先试一遍。`drugox new` 列出会生成的文件；`module new` 列出会生成的文件、迁移，以及会对 `cmd/app/main.go`、`config/config.yaml` 做的修改；`module resource add` 列出会新建和修改的文件，接不进 `module.go` 时还有要手工加的代码；`module consumer add` 列出会新建和修改的文件，以及会加的配置；`migrate new` 打印会建的文件名；`cache add`、`queue add` 列出会新建和修改的文件，以及要手工做的修改；`lang set`、`lang unset` 打印会保存或删除什么。只读的命令没有这个参数。

## 退出码

只有两个：成功是 0，出错是 1，错误信息打印在标准错误。参数不对、命令或 shell 名写错（带 `--help` 时也一样）、目录已经存在、生成或检查失败都是 1。脚本里按是否为 0 判断：

```bash
set -e                                          # 哪一步不是 0 就停下
drugox module new order --dry-run      # 先检查，有问题这里就停
drugox module new order
```

drugox 生成的应用也一样，见 [app：命令行](../../app/README.md#命令行)。

## 界面语言

支持 `en` 和 `zh-CN`。`drugox lang` 显示当前语言及来源；`drugox lang set zh-CN` 保存默认语言，`drugox lang unset` 清除该设置。只想临时切换一次，可运行 `drugox --lang en new --help`。

优先级从高到低：`--lang` → `DRUGOX_LANG` → 已保存的默认语言 → 系统语言 → 英语。

用 drugox 生成的应用，自带命令（`go run ./cmd/app --help`）的帮助和提示也按后四项决定语言，应用没有 `--lang` 参数，见 [app](../../app/README.md#命令行的语言)。
