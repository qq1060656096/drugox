# drugox 0.3.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。可以先用 `lite` 模板运行一个不依赖数据库的 HTTP 服务，也可以选择带缓存、消息队列或独立租户库的模板。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 快速开始：运行第一个 HTTP 服务

需要 Go 1.27 或更高版本；本分支的 [go.mod](go.mod) 指定工具链 `go1.27.5`。在 `0.3.x` 源码根目录运行：

```bash
go run ./cmd/drugox new ../myshop --profile lite --mod-path example.com/myshop --replace "$PWD"
```

脚手架会在相邻的 `myshop` 目录生成项目并运行 `go mod tidy`。目标目录必须不存在或为空。`--replace` 让新项目直接依赖当前检出的源码，不需要已发布的版本标签；运行示例时请保留这份源码。

```bash
cd ../myshop
cp .env.example .env
go run ./cmd/app serve
```

另开一个终端，请求 `hello` 模块提供的接口：

```bash
curl -sS -H 'Accept-Language: en' 'http://localhost:8080/hello?name=Gopher'
```

预期返回 `{"message":"Hi, Gopher!"}`。把请求头的语言改为 `zh-CN`，同一个接口会返回 `{"message":"你好，Gopher！"}`。

## 选择项目模板

六种模板都带 HTTP、配置、日志和多语言支持。创建项目时用 `--profile` 选择；省略时使用 `lite`。

| 模板 | 什么时候选 | 模板带什么 |
| --- | --- | --- |
| [lite](profiles/lite/README.md) | 只需要 HTTP 接口 | `hello` 示例，不依赖外部服务 |
| [queue](profiles/queue/README.md) | 在一台机器上接收并异步处理 webhook | 消息保存在 SQLite 文件中；无需 MySQL、Redis 或 Kafka，编译需要 cgo 和 C 编译器 |
| [standard](profiles/standard/README.md) | 需要带缓存的增删改查服务 | `article` 示例、一个 MySQL 业务库和 Redis；不带消息队列 |
| [plus](profiles/plus/README.md) | 既要增删改查，也要后台消费消息 | 在 `standard` 上增加两个队列示例：`webhook` 走 Kafka，`mail` 走 MySQL |
| [saas](profiles/saas/README.md) | 每个租户需要独立业务库 | 在 `plus` 上区分平台库和租户库；缓存按租户隔离，队列消息携带租户 ID |
| [rag](profiles/rag/README.md) | 检索本地 Markdown 或纯文本文档，回答问题时引用原文片段 | 本地 Ollama 生成向量和回答，PostgreSQL + pgvector 存储并检索片段；无需 Redis 或消息队列 |

带队列的模板把 HTTP 服务和消费者分成两个进程：`serve` 不会消费消息。各模板的启动步骤见表中链接。

## 开发业务模块

[drugox 命令行](cmd/drugox/README.md) 负责生成代码；生成项目中的 `cmd/app` 负责运行服务、任务、迁移和消费者。要在项目中继续使用脚手架，可在 **drugox 源码根目录**运行 `go install ./cmd/drugox`，并确保 Go 的二进制安装目录在 `PATH` 中。

在**生成项目的根目录**运行：

```bash
drugox module new order_item
```

脚手架会按 `.drugox.yaml` 记录的模板创建 `internal/module/order_item/`，不会修改入口文件。按命令输出在 `cmd/app/main.go` 的 `Modules` 中注册新模块，然后运行 `go run ./cmd/app route list` 查看路由。对于使用数据库的项目，`drugox migrate new` 只创建 SQL 文件；填好 SQL 后，用 `go run ./cmd/app migrate up` 执行。

## 组件文档

| 要做什么 | 从哪里看起 |
| --- | --- |
| 注册模块、安排启动和关闭顺序、运行一次性任务 | [app](app/README.md)、[mjob](mjob/README.md) |
| 编写 HTTP 接口、校验输入、翻译响应 | [mhttpx](mhttpx/README.md)、[mvalid](mvalid/README.md)、[mlang](mlang/README.md) |
| 加载配置和环境变量、按通道记录日志 | [mconfig](mconfig/README.md)、[mlog](mlog/README.md) |
| 管理数据库连接、按数据库分组执行 SQL 迁移 | [mdb](mdb/README.md)、[mmigrate](mmigrate/README.md) |
| 连接 Redis、使用进程内或 Redis 缓存 | [mredis](mredis/README.md)、[mcache](mcache/README.md) |
| 发布消息、运行消费者、处理重试和死信 | [mqueue](mqueue/README.md) |
| 识别请求中的租户 ID、按租户选择业务库 | [mtenant](mtenant/)、[saas 示例](profiles/saas/README.md) |

## 许可证

[Apache License 2.0](LICENSE)
