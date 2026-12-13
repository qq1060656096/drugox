# drugox-lite

简体中文 | [English](README.en.md)

单机文章服务，提供与 `standard` 模板相同的 `article` HTTP 接口和命令行。文章直接存入 `runtime/app.db`（SQLite 文件），重启后仍然保留。项目不使用缓存、Redis 或队列，也不需要启动数据库服务。

## 本地运行

需要 Go 1.27 或更新版本，以及 C 编译器（SQLite 驱动需要 cgo）。在生成的项目根目录执行：

```bash
cp .env.example .env
make migrate
make run
```

新项目自带 `runtime/` 目录。`serve` 会打开或创建 SQLite 文件，但不会自动建表。首次使用文章功能前请执行 `make migrate`；如果目录缺失，这条命令会先创建目录，再执行尚未应用的迁移。重复运行不会清空数据。

`make run` 默认监听 `:8080`。在另一个终端用命令行新建文章，再用 HTTP 读取（把 `1` 换成实际返回的 ID）：

```bash
go run ./cmd/app article create --title Hello
curl -sS http://localhost:8080/articles/1
```

## 添加模块

`drugox module new order_item` 以 `internal/module/article` 为样板，复制 `entry`、`service`、`biz`、`data` 四层，并在 `migrations/default/` 下生成新模块的 SQLite 建表迁移。按命令输出在 `cmd/app/main.go` 注册模块，执行 `make migrate` 后再使用新接口。`make test` 使用临时 SQLite 数据库，不需要外部服务。

## 部署

用 `make build` 在目标平台编译，或用 `make docker-build` 构建镜像。容器部署时，把同一个可写持久卷挂到 `/app/runtime`：先运行一次 `migrate up`，再启动 `serve`。库文件和 WAL 文件都应保存在本机磁盘，不要让多台主机通过网络文件系统共享。
