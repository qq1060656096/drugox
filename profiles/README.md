# profiles：项目模板

简体中文 | [English](README.en.md)

Profile 是 `drugox new` 创建项目时使用的模板。它决定新项目有哪些服务、示例模块，以及以后运行 `drugox module new` 时复制哪个模块。未指定 `--profile` 时使用 `lite`。

## 选哪个模板？

五种模板都提供 HTTP、配置、日志和多语言支持。按业务是否需要持久化、消息队列和租户隔离来选，不必为了一个队列就引入 MySQL 和 Redis。

| 模板 | 适用场景 | 数据与队列 | 新模块样板 |
| --- | --- | --- | --- |
| [`lite`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/lite/README.md) | 只需要 HTTP 服务 | 不依赖数据库、Redis 或消息队列 | `hello` |
| [`queue`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/queue/README.md) | 单机处理后台消息，例如接收 webhook 后异步处理 | 队列存在 SQLite 文件中；需要 cgo 和 C 编译器，不需要 MySQL 或 Redis | `hello` |
| [`standard`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/standard/README.md) | 带缓存的增删改查服务 | 单个 MySQL 业务库和 Redis，**不带消息队列** | `article` |
| [`plus`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/plus/README.md) | 业务数据和后台消费都需要 | 在 `standard` 上增加两种队列：`webhook` 走 Kafka，`mail` 走 MySQL | `article` |
| [`saas`](https://github.com/qq1060656096/drugox/blob/dev-1.0.0/profiles/saas/README.md) | 每个租户需要独立业务库 | 在 `plus` 上分出平台库和租户库；缓存按租户隔离，队列消息携带租户 ID | `article` |

`queue`、`plus` 和 `saas` 的队列消费者是单独的示例模块，不是新模块样板。生成新模块不会自动添加消费者。`saas` 的业务请求用 `x-tenant-id` 指定租户，项目命令行用 `--tenant`。

## 生成并运行项目

当前 `0.2.x` 还没有模板源码和根目录 `go.mod`。表中的链接指向 `dev-1.0.0` 的模板指南。以下示例在该分支的完整源码根目录运行，`--replace` 让新项目使用本地 drugox：

```bash
go run ./cmd/drugox new ../myshop --profile standard --mod-path example.com/myshop --replace "$PWD"
```

启动生成的 `standard` 项目（需要 Docker Compose v2）：

```bash
cd ../myshop
cp .env.example .env
docker compose up
```

如果选了 `lite`，复制 `.env` 后运行 `make run` 即可。`queue` 需要先运行 `make migrate`，再运行 `make run`，并在另一个终端运行 `make consumer`；HTTP 服务本身不会消费消息。`plus` 和 `saas` 与 `standard` 一样用 Compose 启动，Compose 会一并启动消费者。

## 创建项目后再加模块

安装 [drugox 命令行](../cmd/drugox/README.md) 后，在生成项目的根目录运行：

```bash
drugox module new order_item
```

`drugox new` 会在项目根目录的 `.drugox.yaml` 记录所选模板。`module new` 按这个名字找到 `profile.yaml` 的 `module_template`，把样板复制到 `internal/module/order_item/`。样板自带的迁移会复制到 `migrations/<分组>/`，序号接在该分组已有迁移之后；生成器不会修改 `cmd/app/main.go`，请按命令输出注册模块。

## 模板如何被发现

在完整源码中，每个模板位于 `profiles/<名字>/`，其中 `profile.yaml` 的 `name` 与目录名一致。`profiles.List()` 按名字列出内嵌模板；`profiles.Get(name)` 返回模板描述和以该目录为根的只读文件系统。生成项目时，`go.mod.tmpl` 渲染为项目的 `go.mod`，`profile.yaml` 不复制到项目中。
