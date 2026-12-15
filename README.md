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

`drugox new` 的参数决定项目用什么运行，记在项目的 `.drugox.yaml` 里，之后 `module new` 按它生成模块。

| 参数 | 可选值 | 默认 |
| --- | --- | --- |
| `--db` | `sqlite`：单机文件；`mysql` | `sqlite` |
| `--cache` | `none`：不缓存；`memory`：进程内；`redis`：多实例共享 | `none` |
| `--queue` | `none`；`database`：消息存在数据库里；`kafka` | `none` |
| `--tenant` | 每个租户一个业务库，HTTP 用请求头 `x-tenant-id`、命令行用 `--tenant` 指定租户 | 单库 |

不带 `--example` 时项目里没有业务模块，也没有示例的路由、数据、迁移或队列资源。需要 MySQL、Redis 或 Kafka 时会生成 `docker-compose.yml`，`make up` 启动它们。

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

`module new` 生成 `internal/module/product/`（HTTP 增删改查和分页、命令行、校验、多语言提示和测试），在 `migrations/business/` 加一个建表迁移，并在 `cmd/app/main.go` 的 `Modules` 中注册它。它按 `.drugox.yaml` 使用项目的业务库和缓存，多租户项目里用当前租户的库；不改其他模块、配置和已有迁移，也不加 topic、消费组或任务。之后改表结构用 `go tool drugox migrate new product <名字>` 新建迁移。

## 组件文档

| 要做什么 | 从哪里看起 |
| --- | --- |
| 注册模块、安排启动和关闭顺序、运行一次性任务 | [app](app/README.md)、[mjob](mjob/README.md) |
| 编写 HTTP 接口、校验输入、翻译响应 | [mhttpx](mhttpx/README.md)、[mvalid](mvalid/README.md)、[mlang](mlang/README.md) |
| 加载配置和环境变量、按通道记录日志 | [mconfig](mconfig/README.md)、[mlog](mlog/README.md) |
| 管理数据库连接、按数据库分组执行 SQL 迁移 | [mdb](mdb/README.md)、[mmigrate](mmigrate/README.md) |
| 连接 Redis、使用进程内或 Redis 缓存 | [mredis](mredis/README.md)、[mcache](mcache/README.md) |
| 发布消息、运行消费者、处理重试和死信 | [mqueue](mqueue/README.md) |
| 识别请求中的租户 ID、按租户选择业务库 | [mtenant](mtenant/)、示例 `saas` |
| 修改脚手架的项目骨架、模块样板和示例 | [templates](templates/README.md) |

## 许可证

[Apache License 2.0](LICENSE)
