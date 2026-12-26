---
id: ch04
title: 实现员工模块 employees
part: 2
depends_on: [ch01, ch02, ch03]
status: done
touches:
  - templates/profiles/saas/internal/module/employees/**
  - templates/profiles/saas/cmd/app/main.go
  - templates/profiles/saas/internal/module/goods/module_test.go
  - cmd/drugox/internal/cli/profile.go
  - cmd/drugox/internal/cli/profile_test.go
  - cmd/drugox/internal/cli/new_test.go
verify:
  - go test ./templates/profiles/saas/...
  - go test ./templates/ ./cmd/drugox/internal/cli/
  - go vet ./templates/profiles/saas/...
  - test -s templates/profiles/saas/internal/module/employees/translations/zh-CN.toml && ! grep -q "other = \"\"" templates/profiles/saas/internal/module/employees/translations/zh-CN.toml
---

## 目标

新模块 `employees`：管理员能在 `/tenant/employees` 下增删改查员工、停用启用、分角色。建员工时同时建他的登录账号，员工能用它登录。

## 背景

路径都相对 `templates/profiles/saas/`。

- 表 `tenant_employee` 在公共库（`migrations/default/000008_*`）：`employee_id`、`tenant_id`、`account_id`、`name`、`mobile`、`email`、`position`、`created_at`、`updated_at`、`is_del`（删的时候写自己的 `employee_id`）、`deleted_at`。Oracle 上 `mobile`、`email`、`position` 可能读出 NULL，当空串。
- 分层和写法照 `internal/module/goods`（分页、增删改查、`PUT` 整体替换、`DELETE` 返回 204、建返回 201 带 `Location`）和 `internal/module/roles`。`data.Tenancy = idb.TenantRows`。
- 别的模块的东西只能这样用：
  - `internal/module/account`：`txn.CreateInternal`、`txn.SetStatus`、`txn.Delete`、`txn.Enabled`（在事务里调）；`account.NewUsecase(a)` 的 `FindForLogin`、`GetAccount`、`ListAccounts`（事务外查）。
  - `internal/module/oauth/txn`：`RevokeAccount`。
  - `internal/module/roles/txn`：`Lock`、`IsAdmin`、`SetAccountRoles`、`RemoveAccount`；`roles.NewUsecase(a)` 的 `ListAccountRoles`；`roles.RequireAdmin(a)`。
  - `internal/infra/iauth`：`PasswordProblem`、`HashPassword`；`internal/infra/icontact`：`Normalize`。
- **SQLite 的公共库只有一个连接**：事务里只能调收 `tx` 的函数，不能调 `NewUsecase` 返回的用例，不然一直等到超时。

### 接口和规则

| 接口 | 说明 |
|---|---|
| `GET /tenant/employees?page=1&size=20` | 分页，新的在前；分页规则和 `goods` 一样 |
| `POST /tenant/employees` | 请求体 `login_name`、`password`、`name`、`mobile`、`email`、`position` |
| `GET /tenant/employees/{id}` | |
| `PUT /tenant/employees/{id}` | 整体替换 `name`、`mobile`、`email`、`position`；登录名、密码不在这里改 |
| `DELETE /tenant/employees/{id}` | 204 |
| `POST /tenant/employees/{id}/disable`、`/enable` | 返回改完的员工 |
| `PUT /tenant/employees/{id}/roles` | 请求体 `{"role_ids": [..]}`，整体替换；空数组是全摘掉 |

一个员工的输出：`employee_id`、`account_id`、`account_code`、`login_name`、`status`（账号的 1 启用／2 停用）、`name`、`mobile`、`email`、`position`、`roles`（`role_id`、`code`、`name`）、`created_at`、`updated_at`。

校验（在 `biz`）：

- `name` 去首尾空白后 1～64 个字符；`position` 最长 128。
- `mobile` 可空；不空时用 `icontact.Normalize(icontact.Mobile, …)`，格式不对是 422。`email` 同理用 `icontact.Email`。两个都不要求唯一。
- `login_name` 必填，整理办法要和登录时一致（`internal/module/oauth/biz/token.go` 的 `normalizeUsername`）：能按手机号整理的就存整理后的，类型记手机号；否则去首尾空白，带 `@` 的按邮箱整理并记邮箱，其余记“自己起的”。最长 128 个字符。
- `password` 必填，用 `iauth.PasswordProblem`；哈希在事务外面算。账号的“验证过的号”不填：没经本人验证。

业务规则：

- 登录名被本租户别的内部账号占了：409 `LOGIN_NAME_TAKEN`。先用 `FindForLogin` 查；插入仍撞上唯一键时，事务回滚后再查一次，是占了就返回同一个错误（照 `internal/module/tenants/data/register.go` 的做法，不认数据库的错误类型）。
- 停用、删除、改角色的对象是自己（员工的 `account_id` 等于当前账号）：409 `CANNOT_CHANGE_SELF`。改自己的姓名等资料可以。
- 停用、删除、改角色的事务，顺序固定：
  1. `roles/txn.Lock`（必须是第一条语句）；
  2. 复查操作人还是管理员而且账号启用（`IsAdmin` 和 `account/txn.Enabled`），不是就返回 403 `ADMIN_REQUIRED`——两个管理员同时互相停用时，后一个在这里被挡住，所以一家至少剩一个管理员；
  3. 找员工（本租户、没删），没有返回 404；
  4. 干活。
- 停用：账号改停用，`oauth/txn.RevokeAccount`。启用：账号改启用（启用也走 1～3，但对象是自己时不拦）。
- 删除：员工软删、账号软删、`RevokeAccount`、`RemoveAccount`，都在一个事务里。删完同一个登录名能再建。
- 改角色：`SetAccountRoles`；有不存在或别家的角色返回 404，什么都不改。
- 别家的员工、删了的员工：404。

操作人的账号 ID 从 `mhttpx.AccountFromContext` 取，由 `entry` 放进 Input（`json:"-"`），不从请求里读。

### 建员工的事务

顺序：`account/txn.CreateInternal` → 插员工行。没有用到 `Lock`：新账号没有角色，不影响管理员人数。

另外提供 `employees/txn.Create(tx, NewEmployee)`，只插员工行（账号已经建好），注册流程（第 5 章）用它；本模块建员工时也用它，插入的代码只写一处。

### 模块和装配

- `Requires: []string{"oauth", "roles"}`；`Routes` 里先 `r.Use(requireLogin)`，再 `r.Use(requireAdmin)`。
- `cmd/app/main.go`：`employees.Module()` 放在 `roles.Module()` 后面、`apps.Module()` 前面。
- `internal/module/goods/module_test.go`：`newFixture` 的 `modules` 加 `employees.Module()`；`TestRoutesRequireLogin` 里加 `require.Subset` 列出八个员工接口。
- `cmd/drugox/internal/cli/profile.go` 的 `Modules`、`profile_test.go` 打印的模块列表、`new_test.go` 的 `TestNewSaaS` 的 `modules`：在 `"roles"` 后面加 `"employees"`。
- 翻译：`translations/zh-CN.toml`，在 `templates/profiles/saas` 目录里提取：

```bash
cfg=$(mktemp -d)/config.yaml && printf 'app:\n  name: demo\n' > "$cfg" && go run ./cmd/app lang extract --config "$cfg" --lang zh-CN
```

## 步骤

- [x] 4.1 写 `biz`、`data`、`txn`：建、看、列、改，带测试
- [x] 4.2 停用、启用、删除、改角色，带测试（自己、别家、锁里复查操作人）
- [x] 4.3 写 `service`、`entry/http.go`、`module.go`，带测试
- [x] 4.4 改 `main.go`、`goods/module_test.go`、生成器的三个文件，补翻译

测试里要管理员时：`idbtest.Seed` 建的三家租户没有系统角色，先用 `roles/txn.CreateAdmin` 和 `SetAccountRoles` 配好。

## 不要做

- 不改密码、不重置密码、不做默认密码和离职。
- 不直接读写 `tenant_account`、`tenant_role`、`tenant_account_role`、`tenant_refresh_token`。
- 不改注册流程（第 5 章）和 `apps`（第 6 章）。
- 不给员工表加状态列。
- `employees/biz`、`employees/txn` 不导入任何模块的根包（`module.go` 所在的包）：注册模块会导入 `employees/txn`，不然会成环。

## 怎么算做完

第一条是整个项目的测试。第二条检查文件组织、各 profile 一致和生成的项目。最后一条确认翻译齐了。
