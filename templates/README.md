# templates

简体中文 | [English](README.en.md)

`templates` 内嵌 `drugox new` 和 `drugox module new` 用的项目骨架、模块样板和五个图书示例。改生成出来的项目、`product` 样板或示例时改这里。

## 目录

| 路径 | 内容 |
| --- | --- |
| `project/` | 唯一的项目骨架，导入路径前缀 `github.com/qq1060656096/drugox/templates/project`。Go 文件是本仓库里能编译、能测试的真代码 |
| `project/internal/infra/bizdb/` | 模块访问业务库的入口：单库项目是 `business` 分组的 `default` 连接，多租户项目是当前租户的库 |
| `project/internal/module/product/` | `drugox module new` 的样板，生成时把 `product` 改成新模块名 |
| `project/internal/module/book/` 等 | 图书示例的模块：`book`、`bookimport`、`lending`、`notice`，只在 `--example` 时复制 |
| `project/migrations/business/` | 样板和示例的建表迁移，SQLite、MySQL 各一份，生成时按模块注册顺序重新编号 |
| `guides/` | 示例的操作说明（中英文各一份），渲染后插进项目 README |

## 生成规则

- 以 `.tmpl` 结尾的文件用 `text/template` 渲染后去掉 `.tmpl`；渲染结果只有空白时不生成。
- Go 文件开头的 `//go:build` 只用 `drugox_tenant`（每个租户一个库）和 `drugox_mysql`（MySQL）时，生成器按项目的能力求值：为假时不复制，为真时复制并去掉这一行。
- 模块目录里的 `_templates/` 不复制，里面是要合并进项目 `config/config.yaml` 的片段：模块的配置段和队列的 topic、生产者、消费组。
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
