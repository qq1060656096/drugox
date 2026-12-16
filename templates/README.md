# templates

简体中文 | [English](README.en.md)

`templates` 内嵌 `drugox new` 和 `drugox module new` 用的项目骨架、两个模块样板和五个图书示例。改生成出来的项目、`product` 和 `ticket` 样板或示例时改这里。

## 图书示例

五个示例共用一份项目骨架。[命令行](../cmd/drugox/internal/cli/example.go) 按 `--example` 的名字决定复制哪些模块、注册顺序和补上的能力，生成器再用同一个名字读 `guides/` 下的中英文说明。不带 `--example` 时，示例的模块和它们的迁移、队列资源都不复制。下表的模块按注册顺序排列，链接到模块的入口文件。

| 示例名称 | 学习主题 | 业务场景 | 业务模块 | 核心能力 |
| --- | --- | --- | --- | --- |
| [`lite`](guides/lite.md) | 基础入门 | 图书管理 | [图书管理（`book`）](project/internal/module/book/module.go) | HTTP、CLI、CRUD、参数校验 |
| [`queue`](guides/queue.md) | 异步任务 | 图书管理、批量导入 | [图书管理（`book`）](project/internal/module/book/module.go)<br>[批量导入（`bookimport`）](project/internal/module/bookimport/module.go) | 异步消费、幂等、重试、死信 |
| [`standard`](guides/standard.md) | 事务与并发 | 图书管理、借阅管理 | [图书管理（`book`）](project/internal/module/book/module.go)<br>[借阅管理（`lending`）](project/internal/module/lending/module.go) | 数据库事务、并发控制、缓存一致性 |
| [`plus`](guides/plus.md) | 可靠事件 | 图书管理、借阅管理、可借提醒 | [图书管理（`book`）](project/internal/module/book/module.go)<br>[借阅管理（`lending`）](project/internal/module/lending/module.go)<br>[可借提醒（`notice`）](project/internal/module/notice/module.go) | 事务发件箱、事件驱动、失败补偿 |
| [`saas`](guides/saas.md) | 多租户 | 多图书馆运营 | [图书管理（`book`）](project/internal/module/book/module.go)<br>[借阅管理（`lending`）](project/internal/module/lending/module.go)<br>[可借提醒（`notice`）](project/internal/module/notice/module.go) | 独立数据库、租户识别、资源隔离 |

加示例或给示例改名时，同时改 `example.go` 和 `guides/<示例名>.md`、`guides/<示例名>.en.md`。

## 目录

| 路径 | 内容 |
| --- | --- |
| `project/` | 唯一的项目骨架，导入路径前缀 `github.com/qq1060656096/drugox/templates/project`。Go 文件是本仓库里能编译、能测试的真代码 |
| `project/internal/infra/bizdb/` | 模块访问业务库的入口：单库项目是 `business` 分组的 `default` 连接，多租户项目是当前租户的库 |
| `project/internal/module/product/` | `drugox module new` 默认模板 `crud` 的样板，生成时把 `product` 改成新模块名 |
| `project/internal/module/ticket/` | 模板 `queue` 的样板：`product` 加上新建事件和消费者，`_templates/` 里是要加进项目配置的 topic、生产者和消费组。两者共有的文件换名后要完全相同，改 `product` 时同样改 `ticket`，`TestQueueTemplateMatchesCRUD` 会检查 |
| `project/internal/module/book/` 等 | 图书示例的模块：`book`、`bookimport`、`lending`、`notice`，只在 `--example` 时复制 |
| `project/migrations/business/` | 样板和示例的建表迁移，SQLite、MySQL 各一份，生成时按模块注册顺序重新编号 |
| `guides/` | 示例的操作说明（中英文各一份），渲染后插进项目 README |

## 生成规则

- 以 `.tmpl` 结尾的文件用 `text/template` 渲染后去掉 `.tmpl`；渲染结果只有空白时不生成。
- Go 文件开头的 `//go:build` 只用 `drugox_tenant`（每个租户一个库）和 `drugox_mysql`（MySQL）时，生成器按项目的能力求值：为假时不复制，为真时复制并去掉这一行。
- 模块目录里的 `_templates/` 不复制，里面是要合并进项目 `config/config.yaml` 的片段：模块的配置段和队列的 topic、生产者、消费组。`drugox new --example` 用它们渲染新项目的配置，`module new --template queue` 把它们插进已有项目的配置。
- 占位词 `drugox-project`、`drugox_project` 换成项目名和库名。

完整说明见包文档：`go doc ./templates`。

## 修改后检查

```bash
go test ./templates/...
go test -tags drugox_tenant ./templates/...
go test -tags drugox_mysql ./templates/...     # 设置 BIZDB_TEST_MYSQL_DSN 时才跑 MySQL 的数据层测试
go test ./cmd/drugox/...
go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/   # 生成各种项目，编译、测试，并按示例说明运行
```
