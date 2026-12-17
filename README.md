# drugox 0.3.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。生成项目时按需选择业务库、缓存、消息队列和是否每个租户一个库；默认组合不依赖任何外部服务。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 快速开始：运行图书示例

需要 Go 1.27 或更高版本（[go.mod](go.mod) 指定工具链 `go1.27.5`）和 C 编译器（SQLite 驱动用 cgo）。可直接从公开的 Go 模块安装最新版脚手架，不用克隆仓库或配置 GitHub 凭据：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

确保 Go 的二进制安装目录在 `PATH` 中，然后在想要存放项目的目录运行：

```bash
drugox new library --example lite --mod-path example.com/library
```

脚手架会创建 `library/`，把自身对应的 drugox 版本写入新项目的 `go.mod`（同时固定为 `go tool drugox`），并运行 `go mod tidy`。目标目录必须不存在或为空。

```bash
cd library
make init                       # 执行迁移；可以重复执行，不清空数据
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

另开一个终端：

```bash
curl -s -H 'Accept-Language: en' localhost:8080/books/1
```

返回图书 1 的 JSON，`isbn` 已去掉连字符：`"isbn":"9780132350884"`。再登记一次同一本书，命令行会报 ISBN 已经登记过。项目的 `README.md` 有这个示例的完整步骤。项目的默认语言是 zh-CN，命令行的提示是中文；要换成英文，改 `config/config.yaml` 的 `lang.default_language`。

## 选择运行能力

`drugox new` 的参数决定项目用什么运行，记在项目的 `.drugox.yaml` 里，之后 `module new` 按它检查能加哪些功能。

| 参数 | 可选值 | 默认 |
| --- | --- | --- |
| `--db` | `sqlite`：单机文件；`mysql`、`postgres`、`sqlserver`、`oracle` | `sqlite` |
| `--cache` | `none`：不缓存；`memory`：进程内；`redis`：多实例共享 | `none` |
| `--queue` | `none`；`database`：消息存在数据库里；`kafka` | `none` |
| `--tenant-dbs` | 加上租户库：每个租户一个库，给多库多租户的模块（`module new --with-tenant-dbs`）用 | 没有租户库 |

每个项目都有一个共享业务库，不分租户和单库多租户（`module new --with-tenant-rows`）的模块的表都在这里。不带 `--example` 时项目里没有业务模块，也没有示例的路由、数据、迁移或队列资源。需要 MySQL、PostgreSQL、SQL Server、Oracle、Redis 或 Kafka 时会生成 `docker-compose.yml`，`make up` 启动它们。PostgreSQL、Oracle 的租户库是同一个库里的 schema；Oracle 和 SQLite 一样要 cgo，运行时还要装 Oracle Instant Client。

## 图书示例

`--example` 在项目里带上一组图书管理模块，每个示例讲一个学习主题，按下表的顺序从基础入门到多租户。每个示例都能从空目录直接运行，缺的能力会自动补上，和示例冲突的参数会报错。运行 `drugox example` 查看列表。

| 示例名称 | 学习主题 | 业务场景 | 业务模块 | 核心能力 |
| --- | --- | --- | --- | --- |
| `lite` | 基础入门 | 图书管理 | 图书管理（`book`） | HTTP、CLI、CRUD、参数校验 |
| `queue` | 异步任务 | 图书管理、批量导入 | 图书管理（`book`）<br>批量导入（`bookimport`） | 异步消费、幂等、重试、死信 |
| `standard` | 事务与并发 | 图书管理、借阅管理 | 图书管理（`book`）<br>借阅管理（`lending`） | 数据库事务、并发控制、缓存一致性 |
| `plus` | 可靠事件 | 图书管理、借阅管理、可借提醒 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | 事务发件箱、事件驱动、失败补偿 |
| `saas` | 多租户 | 多图书馆运营 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | 独立数据库、租户识别、资源隔离 |

带队列的示例把 HTTP 服务和消费者分成两个进程：`make run` 不消费消息，另开终端运行 `make consumer`。示例名只表示学习主题，不是项目档位：开自己的项目时用上面的参数选能力。

## 开发业务模块

[drugox 命令行](cmd/drugox/README.md) 负责生成代码；生成项目中的 `cmd/app` 负责运行服务、任务、迁移和消费者。
在**生成项目的根目录**运行：

```bash
go tool drugox module new product
make init
go run ./cmd/app product create --name Desk
```

`module new` 生成 `internal/module/product/`（HTTP 增删改查和分页、命令行、校验、多语言提示和测试），在 `migrations/business/` 加一个建表迁移，并在 `cmd/app/main.go` 的 `Modules` 中注册它。之后改表结构用 `go tool drugox migrate new product <名字>` 新建迁移。

生成的模块不检查重名：同样的 `create` 执行两次得到两条 ID 不同的记录。要唯一时在迁移里加唯一索引，并在 `biz` 里保存前先查，写法见 `lite` 示例里图书的 ISBN。

### 加功能：--with-*

用参数在增删改查上加功能，参数可以组合：

| 参数 | 中文名称 | 核心能力 |
| --- | --- | --- |
| `--with-queue` | 消息队列 | 生产者、消费者、重试、死信 |
| `--with-job` | 后台任务 | 任务注册、执行、批量处理 |
| `--with-tenant-rows` | 共享库多租户 | `tenant_id` 数据隔离 |
| `--with-tenant-dbs` | 独立库多租户 | 每个租户独立数据库 |

```bash
go tool drugox module new order --with-queue --with-job --with-tenant-rows
# 也可以用 make module name=order with="queue job tenant-rows"
```

- `--with-queue`：新建记录后把事件发到 topic `order.created`，消费组 `order.audit` 处理它，失败时重试，次数用完进死信 `order.audit.dlq`；这些 topic、生产者和消费组加进 `config/config.yaml` 的队列连接 `main`，原有的配置和注释不动。项目要带着队列（`--queue database` 或 `kafka`）。
- `--with-job`：注册任务 `order:purge_inactive`，每批 500 条删除停用超过 30 天的记录并删掉缓存。用 `go run ./cmd/app job run order:purge_inactive` 执行一次，定时交给 crontab 或 K8s CronJob。
- `--with-tenant-rows`：表在共享业务库里，多一列 `tenant_id`，生成的读写都按当前租户过滤；自己加的查询也要从 `data` 包的 `rows()` 开始，`bizdb` 不替你加条件。
- `--with-tenant-dbs`：每个租户一个库，表建在每个租户库里，迁移在 `migrations/tenant/`。项目要用 `drugox new --tenant-dbs` 生成。

两个租户参数只能选一个。分租户的模块用请求头 `x-tenant-id` 或命令行的 `--tenant-id` 指定租户，没有租户时拒绝（HTTP 400）；不分租户的模块不看租户，同一个项目里可以混用。

```bash
make init                                              # 建 orders 表、topic 和消费组
go run ./cmd/app order create --tenant-id a --name Desk   # 保存后发一条新建事件
go run ./cmd/app queue consumer lag                    # order.audit 的 LAG 是 1：还没有消费
make consumer                                          # 另开终端运行，日志里有 msg="order created" ... id=1
```

收到事件后要做的事写在 `service/event.go` 的 `HandleOrderCreated` 里。事件在记录保存之后才发：发送失败时记录已经保存，请求却报错；两者都要保证时用发件箱，做法见示例 `plus`。

## 文档

[文档导航](docs/README.md)按要做的事列出全部文档：入门、开发模块、多租户、消息队列和任务、部署运维、命令行，以及各组件的参考。跨包的指南：

- [在不同的项目里加模块](docs/guides/modules-in-projects.md)：各种数据库和有租户库的项目，两种多租户，模块名、注册和配置的写法
- [给已有的模块加消息队列](docs/guides/add-queue.md)：自己动手加，也能看清 `--with-queue` 做了哪些事
- [让 AI 编程助手给已有的模块加功能](docs/guides/ai-assistant.md)
- [新模块调用 book 模块](docs/guides/call-another-module.md)：跨模块调用和依赖顺序

## 许可证

[Apache License 2.0](LICENSE)
