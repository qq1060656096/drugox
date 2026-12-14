# drugox 命令行

简体中文 | [English](README.en.md)

`drugox` 从内嵌模板生成 Go 项目，也能在已有项目中添加业务模块、创建 SQL 迁移文件。它不启动服务，也不执行迁移；这些操作由生成项目的 `cmd/app` 负责。

## 安装

使用 Go 1.27 或更高版本，从公开模块安装最新版 CLI。无需 GitHub 凭据，也不必为 drugox 设置 `GOPRIVATE`。

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

`@latest` 优先选择最新的正式版本；如果只有预发布版本，则选择最新的预发布版本。如果没有可用的版本标签，Go 会使用默认分支最新提交的伪版本。若要安装 `0.3.x` 分支，将 `@latest` 换成 `@0.3.x`。

确保 `GOBIN`（未设置时通常是 `$(go env GOPATH)/bin`）在 `PATH` 中，再查看安装的版本：

```bash
drugox version
```

## 创建项目

先查看当前版本内嵌的模板名称和说明。省略 `list` 时，`drugox profile` 默认执行同一操作：

```bash
drugox profile list
```

在想存放项目的目录运行，用 `--profile` 选择模板：

```bash
drugox new myshop --profile standard --mod-path example.com/myshop
```

这会在 `myshop/` 中生成项目。目标目录必须不存在或为空。`--mod-path` 指定新项目的 Go 模块路径。新项目默认依赖安装 CLI 时解析出的 drugox 版本，不需要 `--replace`。要指定不同的依赖版本，可用 `--drugox-version`。

默认模板是 `lite`，包含直接读写 SQLite 的 `article` 模块。只需要无数据库的 HTTP 示例时，使用 `--profile hello`。创建选项见 `drugox new --help`；本地文档检索和带引用的问答示例见 [rag 模板指南](../../profiles/rag/README.md)。生成后默认运行 `go mod tidy`；如需稍后手动整理依赖，可加 `--no-tidy`。

如果要测试对 **drugox 源码**的修改，可改在 drugox 仓库根目录运行以下命令。此时生成项目的 `go.mod` 会引用当前本地目录，而不是下载公开版本：

```bash
go run ./cmd/drugox new ../myshop --profile standard --mod-path example.com/myshop --replace "$PWD"
```

## 添加模块和迁移

以下命令在**生成项目的根目录**运行，即包含项目 `go.mod` 的目录：

```bash
drugox module new order_item
```

`module new` 从 `.drugox.yaml` 读取模板名，默认写入 `internal/module/order_item/`。如果旧项目没有 `.drugox.yaml`，用 `--profile` 指定原项目的模板。生成器不会修改 `cmd/app/main.go`；请按输出提示注册新模块。

旧版无数据库的 `lite` 模板现在叫 `hello`。如果项目是用那个旧模板生成的，请把 `.drugox.yaml` 中的 `profile: lite` 改为 `profile: hello`，再运行 `drugox module new`。新版 [`lite`](../../profiles/lite/README.md) 以 SQLite 的 `internal/module/article` 为样板；用新版生成的项目应保留 `profile: lite`。

新版 [`queue`](../../profiles/queue/README.md) 只带 `book` 图书导入示例。保留 `profile: queue`，`module new` 会从 `lite` 引用 `article` 样板，生成普通 SQLite CRUD 模块，不复制消费者。如果旧项目只有 `database.queue`，要使用 CRUD 样板，先在 `config/config.yaml` 中补上 `database.default` 业务库配置，保留原有队列库。要继续生成不访问数据库的模块，可将 `.drugox.yaml` 里的 `profile` 改成 `hello`；这不会删除现有队列。

```bash
drugox migrate new order_item add_status
```

这只会在 `migrations/default/` 创建空 SQL 文件，不会连接数据库。默认文件名以 `.order_item._.sql` 结尾，适用于所有驱动。用 `--group` 改数据库分组；需要为不同驱动分别写 SQL 时，可重复传 `--driver`，如 `--driver mysql --driver postgres`。填好 SQL 后，在已配置数据库和迁移的项目中运行 `go run ./cmd/app migrate up`。

## 界面语言

支持 `en` 和 `zh-CN`。`drugox lang` 显示当前语言及来源；`drugox lang set zh-CN` 保存默认语言，`drugox lang unset` 清除该设置。只想临时切换一次，可运行 `drugox --lang en new --help`。

优先级从高到低：`--lang` → `DRUGOX_LANG` → 已保存的默认语言 → 系统语言 → 英语。

用 drugox 生成的应用，自带命令（`go run ./cmd/app --help`）的帮助和提示也按后四项决定语言，应用没有 `--lang` 参数，见 [app](../../app/README.md#命令行的语言)。
