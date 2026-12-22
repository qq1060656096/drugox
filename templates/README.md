# templates

`templates` 内嵌 `drugox new` 和 `drugox module new` 用的项目骨架、模块样板和六个图书示例。改生成出来的项目、`product` 样板或示例时改这里。

## 图书示例

六个示例共用一份项目骨架。[命令行](../cmd/drugox/internal/cli/example.go) 按 `--example` 的名字决定复制哪些模块、注册顺序和补上的能力，生成器再用同一个名字读 `guides/` 下的中英文说明。不带 `--example` 时，示例的模块和它们的迁移、队列资源都不复制。下表的模块链接到模块的入口文件；各示例的学习主题、核心能力和补上的能力见 [drugox 命令行：创建项目](../cmd/drugox/README.md#创建项目)。

| 示例 | 运行步骤 | 模块（按注册顺序） |
| --- | --- | --- |
| `lite` | [guides/lite.md](guides/lite.md) | [`book`](project/internal/module/book/module.go) |
| `queue` | [guides/queue.md](guides/queue.md) | [`book`](project/internal/module/book/module.go)、[`bookimport`](project/internal/module/bookimport/module.go) |
| `standard` | [guides/standard.md](guides/standard.md) | [`book`](project/internal/module/book/module.go)、[`lending`](project/internal/module/lending/module.go) |
| `plus` | [guides/plus.md](guides/plus.md) | [`book`](project/internal/module/book/module.go)、[`lending`](project/internal/module/lending/module.go)、[`notice`](project/internal/module/notice/module.go) |
| `saas` | [guides/saas.md](guides/saas.md) | [`book`](project/internal/module/book/module.go)、[`lending`](project/internal/module/lending/module.go)、[`notice`](project/internal/module/notice/module.go) |
| `legacy` | [guides/legacy.md](guides/legacy.md) | [`legacy`](project/internal/module/legacy/module.go)、[`loanpoints`](project/internal/module/loanpoints/module.go) |

加示例或给示例改名时，同时改 `example.go` 和 `guides/<示例名>.md`、`guides/<示例名>.en.md`。

## 目录

| 路径 | 内容 |
| --- | --- |
| `project/` | 唯一的项目骨架，导入路径前缀 `github.com/qq1060656096/drugox/templates/project`。Go 文件是本仓库里能编译、能测试的真代码 |
| `project/internal/infra/bizdb/` | 模块访问业务库的入口，按模块 `data` 包的常量 `Tenancy` 选库：不分租户（`NoTenant`）和单库多租户（`TenantRows`）是 `business` 分组的 `default` 连接，多库多租户（`TenantDBs`）是 `tenant` 分组里当前租户的库 |
| `project/internal/module/product/` | `drugox module new` 的样板，生成时把 `product` 的各个词形改成新模块名的（`Product` → `OrderItem`、`productRepo` → `orderItemRepo`、`products` → `order_items`）。各层照 Kratos 命名：`data.NewData`、`NewProductRepo`，`biz.ProductUsecase`，`service.ProductService` 的 `CreateProduct` 等方法收 `*XxxRequest`、返回 `*XxxReply`。`--with-queue`、`--with-job`、`--with-tenant-rows`、`--with-tenant-dbs` 的代码用功能标记写在里面；`--consume` 也从它生成，只留下消费者（功能 `consume`），增删改查的部分（功能 `crud`）都去掉。`_templates/` 里是 `--with-queue`、`--consume` 要加进项目配置的 topic、生产者和消费组 |
| `project/internal/module/book/` 等 | 图书示例的模块：`book`、`bookimport`、`lending`、`notice`、`legacy`、`loanpoints`，只在 `--example` 时复制 |
| `project/migrations/business/` | 样板和示例的建表迁移，SQLite、MySQL、PostgreSQL、SQL Server、Oracle 各一份，生成时复制到模块所在的分组（多库多租户是 `tenant`，其他是 `business`），按模块注册顺序重新编号 |
| `guides/` | 示例的操作说明（中英文各一份），渲染后插进项目 README |

## 生成规则

- 以 `.tmpl` 结尾的文件用 `text/template` 渲染后去掉 `.tmpl`；渲染结果只有空白时不生成。
- Go 文件开头的 `//go:build` 只用选数据库的标签 `drugox_mysql`、`drugox_postgres`、`drugox_sqlserver`、`drugox_oracle` 时，生成器按项目的数据库求值：为假时不复制，为真时复制并去掉这一行。都不带这些标签时是 SQLite，所以 SQLite 的文件写成 `!drugox_mysql && !drugox_postgres && !drugox_sqlserver && !drugox_oracle`。
- 模块和迁移里的功能标记（`//drugox:file`、`//drugox:if`、`elif`、`else`、`end`，SQL 用 `--`，TOML、YAML 用 `#`）按打开的功能留下或去掉代码：`module new` 打开 `crud`，再按 `--with-*` 参数和发布的程序有没有 `serve`（功能 `http`）打开别的，`--consume` 时只打开 `consume`；图书示例只按项目有没有租户库。源码是打开 `crud`、`http`、`queue`、`consume`、`job`、`tenant_rows` 时的样子，`tenant_dbs` 和不分租户的那段是注释掉的，生成时选中就去掉一层注释。Go 的标记不要紧挨着文档注释（gofmt 会挪走它），中间空一行；包文档里的标记写成 `// drugox:if`，`//` 后面有空格。
- 模块目录里的 `_templates/` 不复制，里面是要合并进项目 `config/config.yaml` 的片段：模块的配置段和队列的 topic、生产者、消费组。`drugox new --example` 用它们渲染新项目的配置，`module new` 带 `--with-queue`、`--consume` 时把它们插进已有项目的配置。
- 占位词 `drugox-project`、`drugox_project` 换成项目名和库名。

完整说明见包文档：`go doc ./templates`。

## 修改后检查

```bash
go test ./templates/...
go test -tags drugox_mysql ./templates/...     # 设置 BIZDB_TEST_MYSQL_DSN 时才跑 MySQL 的数据层测试
go test -tags drugox_postgres ./templates/...  # 同上，分别是 BIZDB_TEST_POSTGRES_DSN、
go test -tags drugox_sqlserver ./templates/... # BIZDB_TEST_SQLSERVER_DSN、BIZDB_TEST_ORACLE_DSN，
go test -tags drugox_oracle ./templates/...    # 见 bizdbtest 包；Oracle 要 cgo
go test ./cmd/drugox/...                        # TestSourceMarkers 检查功能标记的写法
go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/   # 生成各种项目，编译、测试，并按示例说明运行
```
