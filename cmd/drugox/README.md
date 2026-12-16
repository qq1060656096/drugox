# drugox 命令行

简体中文 | [English](README.en.md)

`drugox` 按选择的运行能力从内嵌骨架生成 Go 项目，也能在已有项目中添加业务模块、创建 SQL 迁移文件。它不启动服务，也不执行迁移；这些操作由生成项目的 `cmd/app` 负责。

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

在想存放项目的目录运行：

```bash
drugox new myshop --mod-path example.com/myshop
```

这会在 `myshop/` 中生成项目。目标目录必须不存在或为空。`--mod-path` 指定新项目的 Go 模块路径。新项目默认依赖安装 CLI 时解析出的 drugox 版本，并在 `go.mod` 里用 `tool` 指令把这个命令固定下来，之后在项目里用 `go tool drugox` 运行同一版本；要依赖不同的版本，用 `--drugox-version`。生成后默认运行 `go mod tidy`；如需稍后手动整理依赖，可加 `--no-tidy`。

用下面的参数选择项目的运行能力，选择记在项目的 `.drugox.yaml` 里：

| 参数 | 可选值 | 默认 |
| --- | --- | --- |
| `--db` | `sqlite`、`mysql` | `sqlite` |
| `--cache` | `none`、`memory`、`redis` | `none` |
| `--queue` | `none`、`database`、`kafka` | `none` |
| `--tenant` | 每个租户一个业务库 | 单库 |

默认组合不需要任何外部服务；SQLite 驱动用 cgo，编译需要 C 编译器。不带 `--example` 的项目没有业务模块。

`--example` 带上一个图书示例，示例缺的能力会自动补上，和示例冲突的参数会报错（比如 `--example queue --queue none`）。查看示例列表：

```bash
drugox example
```

```bash
drugox new library --example plus --mod-path example.com/library
```

没指定的能力参数按下表补上，指定了的以命令行为准：

| 示例名称 | 业务场景 | 业务模块 | 补上的能力 |
| --- | --- | --- | --- |
| `lite` | 图书管理 | 图书管理（`book`） | 无 |
| `queue` | 图书管理、批量导入 | 图书管理（`book`）<br>批量导入（`bookimport`） | `--queue database` |
| `standard` | 图书管理、借阅管理 | 图书管理（`book`）<br>借阅管理（`lending`） | `--cache memory` |
| `plus` | 图书管理、借阅管理、可借提醒 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | `--cache memory --queue database` |
| `saas` | 多图书馆运营 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | `--tenant --cache memory --queue database`，其中 `--tenant` 不能去掉 |

示例的操作步骤写在生成项目的 `README.md` 里。`.drugox.yaml` 的 `example` 只记录用了哪个示例，以后 `module new` 只按 `db`、`tenant` 和 `queue` 生成模块。

如果要测试对 **drugox 源码**的修改，可改在 drugox 仓库根目录运行以下命令。此时生成项目的 `go.mod` 会引用当前本地目录，而不是下载公开版本：

```bash
go run ./cmd/drugox new ../myshop --mod-path example.com/myshop --replace "$PWD"
```

## 添加模块和迁移

以下命令在**生成项目的根目录**运行，即包含项目 `go.mod` 的目录：

```bash
go tool drugox module new order_item
go tool drugox module new order --template queue   # 新建后发事件，项目要有队列
```

`module new` 按模板生成 `internal/module/<名字>/`，模板用 `--template` 选：

| 模板 | 样板 | 生成什么 | 项目要有 |
| --- | --- | --- | --- |
| `crud`（默认） | `product` | 一张表：HTTP 增删改查和分页、命令行、校验、翻译和测试 | 业务库、`cache.bins.default` |
| `queue` | `ticket` | `crud` 的全部，加上新建后发到 topic `<名字>.created` 的事件，以及处理它的消费组 `<名字>.audit`，失败的进死信 `<名字>.audit.dlq` | 上面两项，再加消息队列（`--queue database` 或 `kafka`） |

它在 `migrations/business/` 已有迁移之后加一个建表迁移（按 `.drugox.yaml` 的 `db` 选 SQLite 或 MySQL），并在 `cmd/app/main.go` 的 `Modules` 中注册模块（`--no-register` 不注册）。它需要的信息都从项目里读：`go.mod` 的模块路径、`.drugox.yaml`，以及 `config/config.yaml` 的 `database.business`、`cache.bins.default`（多租户项目还有 `tenant` 段）；缺了哪一项会说明怎么补。

`queue` 模板把 topic、生产者和消费组加进 `config/config.yaml` 的队列连接 `main`：已有的列表接在后面，没有的键加在连接的最后，原有的内容和注释不动。和已有的名字重名时报错；配置的写法没法自动加时（如列表写成 `[...]`）照常生成模块，打印要手工加的内容。除此之外它不改配置，也从不改其他模块和已有迁移、不加任务。名字只能用小写字母、数字和下划线，不能和已有模块、应用自带的命令或配置段重名。文件先写进 `.drugox/tmp/`，最后一起放到位；中途被打断时，下次运行会先清掉上次留下的模块目录、迁移和对 `main.go`、`config/config.yaml` 的改动，再重新生成。

用 `drugox` 而不是 `go tool drugox` 运行时，版本要和项目依赖的 drugox 一致，不一致会报错并提示改用 `go tool drugox`。

```bash
go tool drugox migrate new order_item add_status
```

这只会在 `migrations/business/` 创建空 SQL 文件，不会连接数据库。默认文件名以 `.order_item._.sql` 结尾，适用于所有驱动。用 `--group` 改数据库分组；需要为不同驱动分别写 SQL 时，可重复传 `--driver`，如 `--driver mysql --driver sqlite`。填好 SQL 后运行 `make init`（或 `go run ./cmd/app migrate up`）。

## 界面语言

支持 `en` 和 `zh-CN`。`drugox lang` 显示当前语言及来源；`drugox lang set zh-CN` 保存默认语言，`drugox lang unset` 清除该设置。只想临时切换一次，可运行 `drugox --lang en new --help`。

优先级从高到低：`--lang` → `DRUGOX_LANG` → 已保存的默认语言 → 系统语言 → 英语。

用 drugox 生成的应用，自带命令（`go run ./cmd/app --help`）的帮助和提示也按后四项决定语言，应用没有 `--lang` 参数，见 [app](../../app/README.md#命令行的语言)。
