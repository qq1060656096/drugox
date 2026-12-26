---
id: ch03
title: 实现角色模块 roles
part: 2
depends_on: [ch01]
status: done
touches:
  - templates/profiles/saas/internal/module/roles/**
  - templates/profiles/saas/cmd/app/main.go
  - templates/profiles/saas/internal/module/goods/module_test.go
  - cmd/drugox/internal/cli/profile.go
  - cmd/drugox/internal/cli/profile_test.go
  - cmd/drugox/internal/cli/new_test.go
verify:
  - go test ./templates/profiles/saas/...
  - go test ./templates/ ./cmd/drugox/internal/cli/
  - go vet ./templates/profiles/saas/...
  - test -s templates/profiles/saas/internal/module/roles/translations/zh-CN.toml && ! grep -q "other = \"\"" templates/profiles/saas/internal/module/roles/translations/zh-CN.toml
---

## 目标

新模块 `roles`：管理员能在 `/tenant/roles` 下增删改查本租户的自定义角色；提供“只有管理员能调”的中间件 `roles.RequireAdmin`；提供 `roles/txn` 给注册和员工模块在事务里建系统角色、分配角色。

## 背景

路径都相对 `templates/profiles/saas/`。

- 表已经在 `migrations/default/000007_*_create_tenant_role.roles.*.sql`：`tenant_role`（`role_id`、`tenant_id`、`type` 1 系统 2 自定义 3 应用、`audience` 1 内部 2 外部、`app_id`、`code`、`name`、时间两列；`(tenant_id, audience, code)` 唯一）和 `tenant_account_role`（`tenant_id`、`account_id`、`role_id`、`created_at`；主键 `(account_id, role_id)`）。两张表在公共库。
- 模块照 `internal/module/apps` 和 `internal/module/goods` 写：`entry → service → biz ← data`，包文档只写在各层的 `doc.go`，`XxxUsecase`／`XxxRepo`／`XxxService` 放在按名字命名的文件里；`service` 是 Input／Output，`biz` 是 Params 和业务对象（工厂 `NewXxx`，校验只在 biz），`data` 的 `record` 私有。约定见项目的 `AGENTS.md.tmpl`。
- 分租户：`data.Tenancy = idb.TenantRows`，`data` 里写 `rows(tx)` 这样的起点（照 `internal/module/apps/data/data.go`），两张表的每条读写都带 `tenant_id`。`idb` 只选库，不替查询加条件。
- 鉴权：`oauth.RequireLogin(a)` 之后，`mtenant` 里有租户，`mhttpx.AccountFromContext(ctx)` 有账号，`ID` 是账号 ID 的十进制字符串。
- 中间件的写法照 `internal/module/apps/entry/require_http.go`，组装照 `apps/module.go` 的 `RequireApp`。
- 模块不直接读别的模块的表。

### 规则

- 列表不分页，返回 `{"items": [...]}`，系统角色排在最前，其余按 `role_id`。只返回 `audience = 1` 的。
- 一个角色的输出：`role_id`、`type`、`code`、`name`、`created_at`、`updated_at`。系统角色库里 `name` 是空串，返回时给 `mlang.T(ctx, "Administrator")`（中文译文“管理员”）。
- 建、改的参数：`code`（去首尾空白、转小写后 1～64 个字符，只能是 `a-z0-9_-`，不能是 `admin`）、`name`（去首尾空白后 1～64 个字符）。新角色固定 `type=2`、`audience=1`、`app_id=0`。改是整体替换（`PUT`）。
- 只有 `type=2` 能改、能删。改、删别的类型返回 409 `ROLE_NOT_EDITABLE`。
- 还有账号分着的角色不能删：409 `ROLE_IN_USE`。软删的账号的分配行由删员工的流程清掉，这里只看有没有行。
- 编码重复：409 `ROLE_CODE_TAKEN`。判断方法照 `internal/module/tenants/data/register.go`：不认数据库的错误类型，插入或更新失败后到事务外查编码是不是被占了。
- 别家的角色、不存在的角色：一样是 404。
- 删角色和分角色要用同一把锁（见下面的 `Lock`），不然一边删、一边分会留下指向空角色的行。

### `roles/txn`

都收调用方的事务 `tx` 和 `tenantID`，不看 ctx 里的租户：

| 函数 | 做什么 |
|---|---|
| `Lock(tx, tenantID)` | 锁住这家租户的分配：`UPDATE tenant_role SET updated_at = updated_at WHERE tenant_id = ? AND type = 1`。五种数据库上都会拿到行锁（SQLite 是写锁）。**必须是事务里的第一条语句**，MySQL 的可重复读才能看到前一个事务提交的结果 |
| `CreateAdmin(tx, tenantID, now) (roleID, error)` | 建系统角色：`type=1`、`audience=1`、`code="admin"`、`name=""` |
| `IsAdmin(tx, tenantID, accountID) (bool, error)` | 这个账号分没分系统角色 |
| `SetAccountRoles(tx, tenantID, accountID, roleIDs, now) error` | 整体替换这个账号的角色。`roleIDs` 去重；有一个不是本租户 `audience=1` 的角色就返回 `biz.ErrNotFound`，什么都不改 |
| `RemoveAccount(tx, tenantID, accountID) error` | 删掉这个账号的全部分配 |

### 业务用例和中间件

- `biz.RoleUsecase`：`ListRoles`、`GetRole`、`CreateRole`、`UpdateRole`、`DeleteRole`、`IsAdmin(ctx, accountID)`、`ListAccountRoles(ctx, accountIDs []uint64) (map[uint64][]*Role, error)`（员工列表要批量取）。
- `roles.NewUsecase(a)`：给别的模块用，写法照 `account.NewUsecase`。
- `roles.RequireAdmin(a)`：返回中间件，挂在 `oauth.RequireLogin` 后面。账号没分系统角色时响应 403，业务错误码 `ADMIN_REQUIRED`，句子用 `mlang.T`。每个请求查一次，不缓存。ctx 里没有账号是程序错误，500。
- 模块：`Requires: []string{"oauth"}`，`Routes` 里先 `r.Use(requireLogin)` 再 `r.Use(requireAdmin)`，然后注册路由。

### 装进项目

- `cmd/app/main.go`：`roles.Module()` 放在 `oauth.Module()` 后面、`apps.Module()` 前面。
- `internal/module/goods/module_test.go`：`newFixture` 的 `modules` 按同样顺序加 `roles.Module()`；`TestRoutesRequireLogin` 里加一条 `require.Subset`，列出 `GET /tenant/roles`、`POST /tenant/roles`、`GET|PUT|DELETE /tenant/roles/{id}`。
- `cmd/drugox/internal/cli/profile.go` 里 `saas` 的 `Modules` 和 `profile_test.go` 里打印的模块列表、`new_test.go` 里 `TestNewSaaS` 的 `modules`：都在 `"oauth"` 后面加 `"roles"`。`new_test.go` 里“六个模块”的注释跟着改数字。

### 翻译

本模块的 `translations/zh-CN.toml`，格式照 `internal/module/goods/translations/zh-CN.toml`。在 `templates/profiles/saas` 目录里可以这样提取：

```bash
cfg=$(mktemp -d)/config.yaml && printf 'app:\n  name: demo\n' > "$cfg" && go run ./cmd/app lang extract --config "$cfg" --lang zh-CN
```

提取后把新增的空译文填上。

## 步骤

- [x] 3.1 写 `biz`（角色、参数、错误、`RoleRepo`、`RoleUsecase`）和 `data`，带测试
- [x] 3.2 写 `txn`（`doc.go`、`txn.go`），带测试：别家租户的角色分不上、`SetAccountRoles` 整体替换、`IsAdmin`
- [x] 3.3 写 `service`、`entry/http.go`、`entry/require_http.go`、`module.go`，带测试（`service` 照别的模块加 `imports_test.go`）
- [x] 3.4 改 `main.go`、`goods/module_test.go`、生成器的三个文件，补翻译

## 不要做

- 不做权限点、应用角色、外部角色；`type=3`、`audience=2` 只保留列。
- 不加分配角色的 HTTP 接口（在员工模块，第 4 章）。
- 不在注册流程里建系统角色（第 5 章）。
- 不改 `apps` 模块（第 6 章）。
- `roles/biz`、`roles/txn` 不导入任何模块的根包（`module.go` 所在的包）：注册模块会导入 `roles/txn`，不然会成环。
- 不在事务里调别的模块的 `NewUsecase` 返回的用例：SQLite 只有一个连接，会卡死。

## 怎么算做完

第一条是整个项目的测试。第二条里 `templates` 包检查文件组织和各 profile 的一致，`cli` 包检查生成的项目里模块名单对。最后一条确认翻译文件在、没有空译文。
