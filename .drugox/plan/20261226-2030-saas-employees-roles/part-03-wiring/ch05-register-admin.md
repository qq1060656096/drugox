---
id: ch05
title: 注册时建管理员角色和注册人的员工资料
part: 3
depends_on: [ch03, ch04]
status: done
touches:
  - templates/profiles/saas/internal/module/tenants/**
  - templates/profiles/saas/internal/module/goods/module_test.go
verify:
  - go test ./templates/profiles/saas/...
  - go test ./templates/
  - go vet ./templates/profiles/saas/...
---

## 目标

注册一家租户后：有系统角色 `admin`，注册人的账号分着它，并有一行员工资料。注册人登录后能直接调 `/tenant/employees`、`/tenant/roles`。

## 背景

路径都相对 `templates/profiles/saas/internal/module/`。

- 注册接口 `POST /public/tenant/register`。流程：`tenants/entry/http.go` → `tenants/service/register.go`（`RegisterTenantInput`）→ `tenants/biz/register.go`（`RegisterTenantParams`、`Registration`、`NewRegistration` 做整理和校验）→ `tenants/data/register.go`（`Register` 在一个事务里用掉验证码、挑业务库、建租户、用 `accounttxn.CreateInternal` 建第一个账号）。
- `roles/txn` 有 `CreateAdmin(tx, tenantID, now)`、`SetAccountRoles(tx, tenantID, accountID, roleIDs, now)`；`employees/txn` 有 `Create(tx, NewEmployee)`。`tenants` 只用它们的 `txn` 包，不依赖那两个模块本身（和现在用 `account/txn`、`verification/txn` 一样），所以 `tenants` 的 `Requires` 不变。
- `register.go` 的注释写着：事务里几步的顺序固定，不要换。新的三步接在建账号**后面**。

### 规则

- 注册请求加可选的 `name`（注册人的姓名），去首尾空白后最长 64 个字符；空的就用整理过的手机号当姓名。太长是 422，字段名 `name`。
- 员工资料：`name` 如上，`mobile` 是注册的手机号，`email`、`position` 空。
- 任何一步失败，整个注册回滚，验证码还能再用（现有行为，新步骤放在同一个事务里自然满足）。
- 注册的响应不变。

## 步骤

- [x] 5.1 `RegisterTenantInput`、`RegisterTenantParams`、`Registration` 加 `Name`，整理和校验放在 `NewRegistration`；`tenants/entry/http.go` 里请求体的说明补上 `name`
- [x] 5.2 `data/register.go` 在建账号后依次：`CreateAdmin` → `SetAccountRoles` → `employees/txn.Create`。`RegisterRepo` 接口和包文档的说明补上
- [x] 5.3 测试：`biz` 测 `name` 的整理和默认值；`data` 测注册后三张表的内容、失败时一行不留。`goods/module_test.go`（装着全部模块，用真的注册接口）里加一个测试：注册 → 登录 → `GET /tenant/employees` 看到自己且角色是 `admin` → 建一个员工 → 那个员工登录 → 他调 `GET /tenant/employees` 得 403 `ADMIN_REQUIRED` → 管理员停用他 → 他下一次请求得 403 `ACCOUNT_DISABLED`

## 不要做

- 不给已经注册过的租户补数据。
- 不改 `apps`（第 6 章，和本章同时做）。
- 不改注册接口的地址和响应。

## 怎么算做完

三条命令分别跑项目测试、文件组织检查、静态检查。
