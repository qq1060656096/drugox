---
id: ch09
title: 写 tenants 模块：查租户、登记业务库
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/module/tenants/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/module/tenants/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/internal/module/tenants/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/internal/module/tenants/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/internal/module/tenants/... ./templates/profiles/saas-shard/cmd/app/'
---

## 目标

登录和鉴权能查到租户，并知道它能不能用。运维能用命令登记业务库，决定哪个库收新租户。

## 背景

- 模块目录 `templates/profiles/saas-shard/internal/module/tenants/` 已经有第 1 章写的架子，也已注册。模块不能叫 `tenant`：那是框架保留的配置段名。
- 表 `tenant`、`business_database` 在公共库，不分租户：数据层直接用 `a.DB.MustDefault()`。列见 `templates/profiles/saas-shard/migrations/default/000004_…`。
- 业务库先写在配置 `database.business` 里，再登记到表 `business_database`。`accept_new_tenant` 是 1 的才收新租户。`idb.Databases(a.DB)` 列出配置里的库名。
- 注册在第 11 章做，也在这个模块里。这一章不写注册。

### 从哪里搬

另一个仓库 `/Users/qc/workspace/dhb/drugate` 的 `0.1.x` 分支有做好的 MySQL 版，用 `git -C /Users/qc/workspace/dhb/drugate show 0.1.x:<路径>` 读，列文件用 `git -C /Users/qc/workspace/dhb/drugate ls-tree -r --name-only 0.1.x <目录>`。只读，不要切那个仓库的分支。

文件 `internal/module/tenants/biz/tenant.go`、`internal/module/tenants/data/tenant.go` 和它们的测试。业务库的登记那边没有，是新写的。

那边是旧写法（`XxxRequest`、`XxxReply`，校验在 `service`），搬过来要改成下面的约定。

那边的租户有语言、默认密码、删除这几列，这里的表没有，去掉。

### 分层的写法（仓库约定，照它写）

- 依赖方向 `entry → service → biz ← data`。每层的包文档只写在 `doc.go`；`biz/<名>.go` 放 `<名>Usecase`，`data/<名>.go` 放 `New<名>Repo`，`service/<名>.go` 放 `<名>Service`，`entry` 按调用方分 `http.go`、`cmd.go`。`TestModuleLayout` 检查这些。
- `service` 收 `<方法名>Input`，返回 `<资源>Output`，只转换类型，一个方法只调一个 usecase 方法。校验、整理、默认值都在 `biz`：收 `<方法名>Params`，返回业务对象，新的业务对象用工厂 `New<资源>` 造。`data` 收发业务对象，表的一行是私有的 `record`。
- 注释用中文，导出的标识符都有以名字开头的注释。错误信息、日志、测试名用英文。给用户看的话用 `mlang.T`，译文写在模块的 `translations/zh-CN.toml`。
- 时间一律 UTC、截到微秒，由 `biz` 的时钟给，测试能换掉它。
- 参考已有的写法：`templates/module/internal/module/product/`（分层）、`templates/profiles/saas/internal/module/book/`（经过 `idb` 读写）。

## 步骤

- [x] 9.1 `biz/tenant.go`：业务对象 `Tenant`、`TenantUsecase`，方法 `GetTenant(ctx, id)`、`GetTenantByCode(ctx, code)`、`Tenant.Usable(now) error`。停用返回 `ErrDisabled`；到期时间不晚于现在返回 `ErrExpired`；找不到返回 `ErrNotFound`。
- [x] 9.2 租户编号存大写。写一个 `NormalizeCode`：去首尾空格、转大写，查询前先用它，第 11 章注册也用它。
- [x] 9.3 `biz/database.go`：`DatabaseUsecase`，方法 `AddDatabase`、`ListDatabase`、`SetAcceptNewTenant`。登记的库必须在配置里，不在就报错并列出配置里有哪些；重复登记报错，不改原来的。
- [x] 9.4 `data/tenant.go`、`data/database.go`、`service/database.go`。
- [x] 9.5 `entry/cmd.go`，输出用英文：

  | 命令 | 做什么 |
  |---|---|
  | `tenants database add <名字> [--accept-new-tenant]` | 登记，默认不收新租户 |
  | `tenants database list` | 列出名字、在不在配置里、收不收新租户、已有几家租户 |
  | `tenants database open <名字>`、`close <名字>` | 开始收、不再收新租户；已有的租户不受影响 |

- [x] 9.6 `module.go`：组装，导出 `NewUsecase(a *app.App) (*biz.TenantUsecase, error)`。读配置段 `tenants` 留到第 11 章。
- [x] 9.7 测试：编号大小写、带空格都能查到；停用、到期、没到期；登记不在配置里的库、重复登记；`close` 之后列表里显示不收。

## 不要做

- 不写注册。
- 不做建租户、停用租户的命令和平台管理后台。
- 不替用户建数据库：建库、写配置、跑迁移是部署的步骤。

## 怎么算做完

- `./templates/`：文件组织合规。
- 模块的测试：查租户和登记业务库的规则都有用例，命令有测试。
