# profiles：项目模板

简体中文 | [English](README.en.md)

Profile 是 `drugox new` 创建项目时使用的模板。它决定新项目有哪些服务、示例模块，以及以后运行 `drugox module new` 时复制哪个模块。未指定 `--profile` 时使用 `lite`。

## 选哪个模板？

七种模板都提供 HTTP、配置、日志和多语言支持。按业务是否需要持久化、消息队列和租户隔离来选，不必为了一个队列就引入 MySQL 和 Redis。

| 模板 | 适用场景 | 数据与队列 | 新模块样板 |
| --- | --- | --- | --- |
| [`hello`](hello/README.md) | 只需要 HTTP 服务 | 不依赖数据库、Redis 或消息队列 | `hello` |
| [`lite`](lite/README.md) | 单机文章增删改查 | SQLite 文件，不使用缓存或队列；编译需要 cgo 和 C 编译器 | `article` |
| [`queue`](queue/README.md) | 单机批量导入图书、按 ISBN 去重和处理死信 | `book` 使用独立的 SQLite 业务库和队列库；需要 cgo 和 C 编译器 | `lite` 的 `article` |
| [`standard`](standard/README.md) | 带缓存的增删改查服务 | 单个 MySQL 业务库和 Redis，**不带消息队列** | `article` |
| [`plus`](plus/README.md) | 业务数据和后台消费都需要 | 在 `standard` 上增加两种队列：`webhook` 走 Kafka，`mail` 走 MySQL | `article` |
| [`saas`](saas/README.md) | 每个租户需要独立业务库 | 在 `plus` 上分出平台库和租户库；缓存按租户隔离，队列消息携带租户 ID | `article` |
| [`rag`](rag/README.md) | 检索本机文档，按原文回答并给出引用 | PostgreSQL + pgvector、本地 Ollama；不带队列或 Redis | `hello` |

`queue` 只带一个 `book` 模块，展示从提交到消费入库的全过程。`queue`、`plus` 和 `saas` 生成新模块时都不会自动添加消费者。`saas` 的业务请求用 `x-tenant-id` 指定租户，项目命令行用 `--tenant`。

## 生成并运行项目

安装 [drugox 命令行](../cmd/drugox/README.md) 后，在想存放项目的目录运行：

```bash
drugox new myshop --profile standard --mod-path example.com/myshop
```

启动生成的 `standard` 项目（需要 Docker Compose v2）：

```bash
cd myshop
cp .env.example .env
docker compose up
```

如果选了 `hello`，复制 `.env` 后运行 `make run` 即可。`lite` 先运行 `make migrate` 建文章表，再运行 `make run`。`queue` 需要先运行 `make migrate`，再运行 `make run`，并在另一个终端运行 `make consumer`；HTTP 服务本身不会消费消息。`plus` 和 `saas` 与 `standard` 一样用 Compose 启动，Compose 会一并启动消费者。

## 创建项目后再加模块

安装 [drugox 命令行](../cmd/drugox/README.md) 后，在生成项目的根目录运行：

```bash
drugox module new order_item
```

`drugox new` 会在项目根目录的 `.drugox.yaml` 记录所选模板。`module new` 按这个名字找到 `profile.yaml` 的 `module_template`，把样板复制到 `internal/module/order_item/`。样板自带的迁移会复制到 `migrations/<分组>/`，序号接在该分组已有迁移之后；生成器不会修改 `cmd/app/main.go`，请按命令输出注册模块。

`module_template` 可以是模板内的路径，也可以用 `<模板名>:<路径>` 引用其他模板的样板。例如 `queue` 使用 `lite:internal/module/article`：新项目不包含 `article` 目录，添加业务模块时从内嵌的 `lite` 复制普通 SQLite CRUD 代码和建表迁移。项目仍记录 `profile: queue`。

## 模板如何被发现

在完整源码中，每个模板位于 `profiles/<名字>/`，其中 `profile.yaml` 的 `name` 与目录名一致。`profiles.List()` 按名字列出内嵌模板；`profiles.Get(name)` 返回模板描述和以该目录为根的只读文件系统。生成项目时，`go.mod.tmpl` 渲染为项目的 `go.mod`，`profile.yaml` 不复制到项目中。
