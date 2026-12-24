---
id: ch13
title: 加鉴权中间件，挂到商品接口
part: 5
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/module/oauth/**
  - templates/profiles/saas-shard/internal/module/goods/**
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/...'
  - 'grep -q "Routes:" templates/profiles/saas-shard/internal/module/goods/module.go'
---

## 目标

`/goods` 下的接口带着有效的 access token 才能用，而且只能看到 token 里那家租户的商品。租户、账号停用后，下一次请求就进不来。

## 背景

- `templates/profiles/saas-shard/internal/module/oauth/` 已经能发 token（第 12 章）；`goods` 的接口写好了，但 `module.go` 里没有挂 `Routes`（第 10 章）。
- 框架有现成的中间件，在 `mhttpx/auth.go`：`BearerAuthenticator(verify)`、`Authenticate`、`RequireAuth`、`AccountFromContext`。返回 `mhttpx.ErrUnauthenticated` 时它响应 401 并带上 `WWW-Authenticate`；返回 `*mhttpx.Error` 时按里面的状态码响应。
- 框架没有给整个应用挂中间件的地方，模块的 `Routes` 拿到的是自己的路由分组，在里面 `r.Use` 就只管这个模块。
- 租户放进 ctx 用 `mtenant.WithID(ctx, strconv.FormatUint(id, 10))`，`idb` 从那里取。项目的配置没有 `tenant:` 段，框架不会从请求头里认租户。
- 查租户用 `tenants.NewUsecase(a)`，查账号用 `account.NewUsecase(a)`（租户从 ctx 取），验 token 用 `iauth.TokenSigner.Verify`。

分层的写法照模块里已有的文件：`biz/auth.go` 放 `AuthUsecase`，`service/auth.go` 放 `AuthService`，`entry/auth_http.go` 放中间件（`entry` 只许 `<资源>_http.go` 这种文件名，`TestModuleLayout` 会检查）。注释用中文，错误信息和测试名用英文，给用户看的话用 `mlang.T` 并补译文。

## 规则

按顺序判断，前一步不过就停：

| 情况 | 响应 |
|---|---|
| 没带 token、不是 Bearer | 401 |
| 签名不对、过期、格式不对 | 401 |
| 租户找不到，或账号找不到 | 401 |
| 租户停用、租户到期 | 403，`TENANT_DISABLED`、`TENANT_EXPIRED` |
| 账号停用 | 403，`ACCOUNT_DISABLED` |
| `credential_version` 和账号现在的不一样 | 401 |

都通过后，把租户放进 ctx，把账号放进 `mhttpx.Account`（`ID`、`TenantID`、`Claims` 里放登录名和账号编号）。

## 步骤

- [x] 13.1 `biz/auth.go`：`AuthUsecase.Authenticate(ctx, accessToken) (*Identity, error)`，按上表判断。
- [x] 13.2 `service/auth.go`、`entry/auth_http.go`：中间件 `RequireLogin`，用 `mhttpx` 的现成部分拼，再把租户放进 ctx。
- [x] 13.3 `oauth/module.go` 导出 `RequireLogin(a *app.App) (func(http.Handler) http.Handler, error)`，包文档写明别的模块怎么用：`Requires` 写上 `oauth`，`Boot` 里取中间件，`Routes` 里 `r.Use`。
- [x] 13.4 `goods/module.go`：`Requires: []string{"oauth"}`，挂上中间件再挂路由，去掉第 10 章留的那句注释。
- [x] 13.5 测试：上表每一行一个用例；请求头带 `x-tenant-id: 3`、token 是 1 号租户的，看到的还是 1 号的商品；注册、登录、发验证码不带 token 也能用；用真的 `goods` 路由测一遍，确认没有漏挂的接口。

## 不要做

- 不查 `chain_id` 有没有作废：退出后 access token 最多还能用 1 小时，这是定好的。
- 不做角色和权限。
- 不改 `mhttpx`、`app`，不缓存租户和账号。

## 怎么算做完

- `saas-shard` 的全部测试通过，包括每一种拒绝。
- 最后一条命令：商品的路由挂上了。
