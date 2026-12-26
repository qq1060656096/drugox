---
id: ch02
title: 让账号能停用、启用、删除并作废它的登录
part: 1
depends_on: []
status: done
touches:
  - templates/profiles/saas/internal/module/account/**
  - templates/profiles/saas/internal/module/oauth/txn/**
  - templates/profiles/saas/internal/module/oauth/module.go
verify:
  - go test ./templates/profiles/saas/internal/module/account/... ./templates/profiles/saas/internal/module/oauth/...
  - go test ./templates/
  - go vet ./templates/profiles/saas/...
---

## 目标

别的模块能在自己的事务里停用、启用、软删一个内部账号，作废它的全部 refresh token；能按一批 ID 查账号。不加任何 HTTP 接口。

## 背景

路径都相对 `templates/profiles/saas/internal/module/`。

- `account` 模块管公共库的表 `tenant_account`。`account/txn/txn.go` 的 `CreateInternal(tx, NewAccount)` 是现成的“给别的模块在事务里调”的写法：收调用方的 `tx`，不看 ctx 里的租户，租户 ID 由参数给。
- `account/biz/account.go`：`AccountUsecase` 有 `FindForLogin`、`GetAccount`，仓储接口 `AccountRepo` 在同一文件；`account/data/account.go` 实现它，所有查询从 `rows(tx)` 开始（按 ctx 的租户过滤），只查 `is_del = 0`。
- 账号的软删：`is_del` 写自己的 `account_id`，`deleted_at` 写时间，两个一起改（库里有约束）。
- `oauth` 模块管表 `tenant_refresh_token`，作废是写 `revoked_at`（见 `oauth/data/refresh_token.go` 的 `RevokeChain`）。它现在没有 `txn` 包。
- 鉴权每次都查账号状态（`oauth/biz/auth.go`），停用、删除以后下一次请求就进不来，不用另做什么。作废 refresh token 是为了账号重新启用后，旧的登录不会复活。

## 步骤

- [x] 2.1 `account/txn` 加三个函数（可以放在 `txn.go`），都收 `tx *gorm.DB`、`tenantID`、`accountID`，条件里必须带 `tenant_id`、`account_type = biz.TypeInternal` 和 `is_del = 0`：
  - `SetStatus(tx, tenantID, accountID, status int8, now)`：改 `status`、`updated_at`；没有这个账号返回 `biz.ErrNotFound`。状态本来就是这个值时不算错（MySQL 对没改动的行报 0 行受影响，所以不能靠受影响行数判断有没有这个账号，要先查）。
  - `Delete(tx, tenantID, accountID, now)`：软删；没有返回 `biz.ErrNotFound`。
  - `Enabled(tx, tenantID, accountID) (bool, error)`：账号存在、没删、启用时返回 true。
  - 时间一律 `UTC().Truncate(time.Microsecond)`，和 `CreateInternal` 一样。
- [x] 2.2 `account/biz` 的 `AccountUsecase` 加 `ListAccounts(ctx, ids []uint64) ([]*Account, error)`，仓储接口加对应方法：只返回当前租户没删的；别家的、删了的直接不在结果里；`ids` 为空返回空，不查库。
- [x] 2.3 新建 `oauth/txn`（`doc.go` 加 `txn.go`，写法照 `account/txn`）：`RevokeAccount(tx, tenantID, accountID, now)`，把这个账号还没作废的 refresh token 都标成作废。一张都没有不算错。注意同时有请求在续期时 PostgreSQL 上看不到它刚插入的行——和 `RevokeChain` 一样改到没有行可改为止。
- [x] 2.4 更新 `account/module.go`、`oauth/module.go` 的包文档，提到新的 `txn` 函数。
- [x] 2.5 测试：`account/txn`、`account/data`、`account/biz`、`oauth/txn` 各补对应的测试。连库用 `internal/infra/idb/idbtest` 的 `Open`、`Seed`、`Context`，写法照 `account/txn/txn_test.go`。要测到：别家租户的账号改不到、删掉的账号改不到、删完同一个登录名能再建、只作废这一个账号的 token。

## 不要做

- 不加 HTTP 接口、命令、密码修改。
- 不在 `txn` 里调 `NewUsecase` 之类另开连接的东西：SQLite 的公共库只有一个连接，事务里再借连接会一直等。
- 不改外部账号（`account_type = 2`）。

## 怎么算做完

第一条跑两个模块的测试。第二条里的 `TestModuleLayout` 检查文件组织（包文档只在 `doc.go`）。第三条检查编译和常见错误。
