# 在不同的项目里加模块

简体中文 | [English](modules-in-projects.en.md)

`module new` 的命令在哪种项目里都一样，迁移的写法由项目的 `.drugox.yaml` 决定：

| 项目 | 生成项目 | 新模块的迁移 | 试用时注意 |
| --- | --- | --- | --- |
| SQLite（默认） | `drugox new shop -m example.com/shop` | `migrations/business/000001_<日期>_create_products.product.sqlite.sql` | 直接 `make init` |
| MySQL | `drugox new shop -m example.com/shop --db mysql --cache redis` | `migrations/business/000001_<日期>_create_products.product.mysql.sql` | 先 `cp .env.example .env`、`make up`，再 `make init` |
| PostgreSQL、SQL Server、Oracle | `drugox new shop -m example.com/shop --db postgres`（或 `sqlserver`、`oracle`） | `migrations/business/000001_<日期>_create_products.product.postgres.sql`（或 `.sqlserver.sql`、`.oracle.sql`） | 同 MySQL；Oracle 要先装 Oracle Instant Client |
| 有租户库 | `drugox new saas -m example.com/saas --tenant-dbs` | 带 `--with-tenant-dbs` 的模块在 `migrations/tenant/`，`make init` 在每个租户的库里建表；其他模块在 `migrations/business/` | 分租户的模块命令行加 `--tenant-id <租户>`，HTTP 加请求头 `x-tenant-id` |
| 图书示例 | `drugox new library -m example.com/library --example lite` | `migrations/business/000002_<日期>_create_authors.author.sqlite.sql`，序号接在 `book` 的迁移后面 | 和 SQLite 一样 |

两种多租户都能让每个租户只看到自己的数据：

```bash
# 共享库多租户：任何项目都能用
go tool drugox module new product --with-tenant-rows
make init                                               # products 表多一列 tenant_id
go run ./cmd/app product create --tenant-id a --name Desk
go run ./cmd/app product list --tenant-id b             # "total": 0：租户 b 看不到租户 a 的数据
go run ./cmd/app product list                           # 错误：缺少租户，用 --tenant-id 指定

# 独立库多租户：项目要有租户库
drugox new saas -m example.com/saas --tenant-dbs
cd saas
go tool drugox module new product --with-tenant-dbs
make init                                               # 在 tenant_a、tenant_b 两个库里都建 products 表
go run ./cmd/app product create --tenant-id a --name Desk
curl -s -H 'x-tenant-id: a' localhost:8080/products/1   # make run 运行时
```

上面缺少租户这类提示语按 `lang.default_language` 翻译，生成的项目是 `zh-CN`，改成 `en` 后是英文，见项目 `README.md` 的“提示语的语言”。

模块名、注册和配置的几种写法：

```bash
go tool drugox module new order_item                            # 多个单词用下划线：表和路由是 order_items
go tool drugox module new person --plural people                # 不规则的复数：表和路由是 people
go tool drugox module new audit --no-register                   # 不改 main.go，只打印要加的 import 和 audit.Module()
go tool drugox module new order --with-queue --no-save-config   # 不改 config/config.yaml，只打印要加的队列配置
go tool drugox module new order --with-queue --dry-run          # 什么都不改，只打印会生成的文件和会做的修改
```

