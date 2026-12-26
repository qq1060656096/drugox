---
id: ch06
title: 把应用的开通和启停限给管理员
part: 3
depends_on: [ch03]
status: done
touches:
  - templates/profiles/saas/internal/module/apps/**
verify:
  - go test ./templates/profiles/saas/internal/module/apps/...
  - go test ./templates/
  - go vet ./templates/profiles/saas/...
---

## 目标

开通、启用、停用应用只有管理员能调；看应用商店和开通记录还是任何登录账号都行。

## 背景

路径都相对 `templates/profiles/saas/internal/module/apps/`。

- `entry/http.go` 的 `Routes(r)` 注册六个接口：`GET /tenant/app-store`、`GET /tenant/app-store/{code}`、`POST /tenant/app-store/{code}/install`、`GET /tenant/installed-apps`、`POST /tenant/installed-apps/{code}/enable`、`POST /tenant/installed-apps/{code}/disable`。三个 `POST` 要加限制。
- `module.go`：`Boot` 里取 `oauth.RequireLogin`，`Routes` 里先 `r.Use`。现在 `Requires` 是 `{"tenants", "oauth"}`。
- `internal/module/roles` 提供 `roles.RequireAdmin(a)`：返回挂在登录中间件后面的中间件，不是管理员时响应 403 `ADMIN_REQUIRED`。
- 测试：`entry/http_test.go` 直接调处理器；`module_test.go` 只 Boot 本模块。`idbtest.Seed` 建的租户没有管理员，要测通过的情况时用 `roles/txn.CreateAdmin`、`SetAccountRoles` 配一个。

## 步骤

- [x] 6.1 `Requires` 加 `"roles"`；`Boot` 取 `roles.RequireAdmin`；三个写接口用 `r.With(requireAdmin)` 注册（中间件由 `NewHTTP` 或 `Routes` 传入，二选一，和别处风格一致即可）；更新 `module.go`、`entry` 的说明文字
- [x] 6.2 测试：非管理员调三个写接口得 403 `ADMIN_REQUIRED`、读接口照常；管理员照常；`TestModule` 里的 `Requires` 断言跟着改

## 不要做

- 不限制读接口，不改 `RequireApp`。
- 不改 `goods`。
- 不改 `cmd/app/main.go`：`roles` 已经排在 `apps` 前面。

## 怎么算做完

第一条是本模块的测试。后两条检查文件组织和静态错误。项目里装起全部模块的测试和端到端测试要等同篇的第 5 章做完才能走通注册人开通应用，由第 7 章验。
