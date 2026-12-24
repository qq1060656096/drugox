---
id: ch11
title: 做租户注册，并分配业务库
part: 4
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

`POST /public/tenant/register` 用手机号和验证码注册一家租户：分到一个业务库，建好第一个账号，返回租户编号。

## 背景

- 在模块 `templates/profiles/saas-shard/internal/module/tenants/` 里加。它已经有 `TenantUsecase`、`DatabaseUsecase`、`NormalizeCode`（`biz/tenant.go`、`biz/database.go`）。
- 要用的现成部分：

  | 用什么 | 做什么 |
  |---|---|
  | `verification.NewUsecase(a)` 的 `CheckCode` | 验验证码，返回它的 id |
  | `verification/txn.Consume` | 在注册的事务里用掉验证码 |
  | `account/txn.CreateInternal` | 在注册的事务里建第一个账号 |
  | `isequence.Next(tx, 0, isequence.TenantCode, now)` | 领租户编号，如 `GS000001` |
  | `idb.Databases(a.DB)` | 本进程配置里有哪些业务库 |
  | `iauth`、`icontact` | 密码的检查和哈希、整理手机号 |

- 配置段 `tenants.default_time_zone` 已经在 `config/config.yaml.tmpl`。
- SQLite 每个文件只开一个连接：事务里只能用 `tx`，再去用别的查询会一直等。

### 从哪里搬

另一个仓库 `/Users/qc/workspace/dhb/drugate` 的 `0.1.x` 分支有做好的 MySQL 版，用 `git -C /Users/qc/workspace/dhb/drugate show 0.1.x:<路径>` 读，列文件用 `git -C /Users/qc/workspace/dhb/drugate ls-tree -r --name-only 0.1.x <目录>`。只读，不要切那个仓库的分支。

`internal/module/tenants/` 下的 `biz/register.go`、`data/register.go`、`service/register.go`、`entry/http.go`、`module.go` 和它们的测试。

那边是旧写法（`XxxRequest`、`XxxReply`，校验在 `service`），搬过来要改成下面的约定。

三处不能照搬：那边只认 MySQL 的错误号；撞了编号会在同一个事务里再领一个，PostgreSQL 上事务已经作废；那边没有分配业务库。

### 分层的写法（仓库约定，照它写）

- 依赖方向 `entry → service → biz ← data`。每层的包文档只写在 `doc.go`；`biz/<名>.go` 放 `<名>Usecase`，`data/<名>.go` 放 `New<名>Repo`，`service/<名>.go` 放 `<名>Service`，`entry` 按调用方分 `http.go`、`cmd.go`。`TestModuleLayout` 检查这些。
- `service` 收 `<方法名>Input`，返回 `<资源>Output`，只转换类型，一个方法只调一个 usecase 方法。校验、整理、默认值都在 `biz`：收 `<方法名>Params`，返回业务对象，新的业务对象用工厂 `New<资源>` 造。`data` 收发业务对象，表的一行是私有的 `record`。
- 注释用中文，导出的标识符都有以名字开头的注释。错误信息、日志、测试名用英文。给用户看的话用 `mlang.T`，译文写在模块的 `translations/zh-CN.toml`。
- 时间一律 UTC、截到微秒，由 `biz` 的时钟给，测试能换掉它。
- 参考已有的写法：`templates/module/internal/module/product/`（分层）、`templates/profiles/saas/internal/module/book/`（经过 `idb` 读写）。

## 规则

- 请求：`mobile`、`code`、`tenant_name`、`password` 必填，`tenant_code`、`time_zone` 可以不填。有问题的项一次都列出来。
- 租户名 1 到 64 个字符。密码的规则在 `iauth.PasswordProblem`。时区写地区名，不收 `Local`；没填用配置里的。
- 自己填的租户编号先用 `NormalizeCode` 整理，1 到 32 个字符，不许是 `GS` 加数字。这样永远不会和系统发的号相撞。
- 登录名就是整理过的手机号，也写进 `verified_contact` 和租户的 `registrant_contact`。
- 响应 200 和 `{"tenant_code": "GS000001"}`，不返回 token。

| 情况 | 响应 |
|---|---|
| 内容不对，或验证码不对 | 422，指出是哪个字段 |
| 这个号注册过、自己填的编号被占 | 409，业务错误码 `CONFLICT` |
| 没有业务库收新租户 | 503，业务错误码 `NO_DATABASE_AVAILABLE`，请用户稍后再试，并记一条错误日志 |

## 步骤

- [x] 11.1 `biz/register.go`：`RegisterTenantParams`、工厂 `NewRegistration`、`RegisterUsecase.RegisterTenant`。顺序是：校验、算密码的哈希（慢，放在事务外）、验验证码、交给仓储。
- [x] 11.2 `data/register.go`：`NewRegisterRepo`，一个事务里按固定的顺序做：
  1. 用掉验证码；
  2. 从 `accept_new_tenant = 1`、而且在本进程配置里的业务库中随机挑一个，一个都没有就返回 `biz.ErrNoDatabase`；
  3. 查这个号、自己填的编号有没有被占，占了直接返回对应的错误；
  4. 没填编号就领一个；
  5. 插入租户，写上 `db_name`；
  6. 建第一个账号。
- [x] 11.3 插入租户失败时让整个事务回滚，再到事务外查是不是手机号或编号刚被别人占了，是就返回对应的错误，不是就返回原来的错误。写法参考 `templates/profiles/saas/internal/module/book/data/book.go` 的 `duplicate`。
- [x] 11.4 `service/register.go`、`entry/http.go`、`module.go`：加上路由，读配置段，时区读不出来时启动失败。写译文。
- [x] 11.5 测试：
  - 成功后租户有 `db_name`，账号编号是 `00000001`，验证码已用掉；
  - 任何一步失败，验证码、编号、租户、账号都没有留下；
  - 同一个号同时注册两次，只有一个成功；
  - 10 个不同的号同时注册，都成功，编号不重复；
  - 只分到收新租户的库；没有时返回 503；
  - 自己填 `gs000009` 被拒绝，`acme` 和 `ACME` 是同一个。

## 不要做

- 不重做死锁：第 16 章在真实数据库上跑并发，报死锁再加。
- 不按负载分配，不支持指定业务库。
- 不做邮箱注册，注册完不自动登录。

## 怎么算做完

- 模块的测试：每条规则、每种失败、并发都有用例。
- `./cmd/app/`：模块能注册，配置能通过检查。
