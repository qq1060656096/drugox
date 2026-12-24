---
id: ch08
title: 写 account 模块：找账号、建账号
part: 3
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/module/account/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/module/account/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/internal/module/account/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/internal/module/account/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/internal/module/account/... ./templates/profiles/saas-shard/cmd/app/'
---

## 目标

登录能按租户和登录名找到账号，鉴权能按 id 找到账号，注册能在自己的事务里建好第一个账号。

## 背景

- 模块目录 `templates/profiles/saas-shard/internal/module/account/` 已经有第 1 章写的架子，也已注册。它没有自己的接口：`entry`、`service` 只有 `doc.go`，写明为什么是空的。
- 表 `tenant_account` 在公共库，按 `tenant_id` 分租户：`data` 包声明 `const Tenancy = idb.TenantRows`，读写都从 `rows(tx)` 开始，它用 `idb.TenantID` 取 ctx 里的租户、加上 `tenant_id = ?`。列见 `templates/profiles/saas-shard/migrations/default/000003_…`。
- 编号用 `internal/infra/isequence` 领，号段 `account_code`，每家租户各数各的。
- 测试用 `internal/infra/idb/idbtest`：`Open` 建库，`Seed` 放三个租户，`Context(tb, id)` 给出带租户的 ctx。

### 从哪里搬

另一个仓库 `/Users/qc/workspace/dhb/drugate` 的 `0.1.x` 分支有做好的 MySQL 版，用 `git -C /Users/qc/workspace/dhb/drugate show 0.1.x:<路径>` 读，列文件用 `git -C /Users/qc/workspace/dhb/drugate ls-tree -r --name-only 0.1.x <目录>`。只读，不要切那个仓库的分支。

目录 `internal/module/account/`，含 `txn`。

那边是旧写法（`XxxRequest`、`XxxReply`，校验在 `service`），搬过来要改成下面的约定。

### 分层的写法（仓库约定，照它写）

- 依赖方向 `entry → service → biz ← data`。每层的包文档只写在 `doc.go`；`biz/<名>.go` 放 `<名>Usecase`，`data/<名>.go` 放 `New<名>Repo`，`service/<名>.go` 放 `<名>Service`，`entry` 按调用方分 `http.go`、`cmd.go`。`TestModuleLayout` 检查这些。
- `service` 收 `<方法名>Input`，返回 `<资源>Output`，只转换类型，一个方法只调一个 usecase 方法。校验、整理、默认值都在 `biz`：收 `<方法名>Params`，返回业务对象，新的业务对象用工厂 `New<资源>` 造。`data` 收发业务对象，表的一行是私有的 `record`。
- 注释用中文，导出的标识符都有以名字开头的注释。错误信息、日志、测试名用英文。给用户看的话用 `mlang.T`，译文写在模块的 `translations/zh-CN.toml`。
- 时间一律 UTC、截到微秒，由 `biz` 的时钟给，测试能换掉它。
- 参考已有的写法：`templates/module/internal/module/product/`（分层）、`templates/profiles/saas/internal/module/book/`（经过 `idb` 读写）。

## 规则

- 登录名存小写，查之前也转小写。这样不靠数据库的排序规则，五种库一样。
- 查账号只查没删的（`is_del = 0`）。登录只找内部账号（`account_type = 1`）。
- 别家租户的账号当成找不到。
- 停没停用由调用方判断，这里原样返回。

## 步骤

- [x] 8.1 `biz/account.go`：业务对象 `Account`、`AccountUsecase`、接口 `AccountRepo`、`ErrNotFound`、类型和状态的常量。方法 `FindForLogin(ctx, loginName)`、`GetAccount(ctx, id)`，租户从 ctx 取。
- [x] 8.2 `data/data.go`、`data/account.go`：`NewData(db *idb.DB)`、`rows`、`NewAccountRepo`。
- [x] 8.3 `txn/txn.go`：`CreateInternal(tx *gorm.DB, in NewAccount) (*Created, error)`，在调用方的事务里建一个启用的内部账号，`credential_version` 是 1。给哪家建看 `in.TenantID`，不看 ctx。
- [x] 8.4 领编号：先 `isequence.Next`，返回 `ErrNotDefined` 时用 `isequence.Define` 建这家的号段（没有前缀，8 位）再领。新租户的第一个编号是 `00000001`。
- [x] 8.5 `module.go`：导出 `NewUsecase(a *app.App) (*biz.AccountUsecase, error)`。
- [x] 8.6 测试：1 号租户查不到 2 号租户的账号，按登录名和按 id 都试；大小写不同的登录名是同一个；删了的查不到，它的登录名能再用；同一家登录名重复建不出来；连建两个账号，编号是 `00000001`、`00000002`；ctx 里没有租户时返回 `idb.ErrUnknownTenant`。

## 不要做

- 不做改密码、停用、删除、员工管理的接口。
- 不做外部账号。

## 怎么算做完

- `./templates/`：文件组织合规。
- 模块的测试：租户之间隔离、登录名和编号的规则都有用例。
