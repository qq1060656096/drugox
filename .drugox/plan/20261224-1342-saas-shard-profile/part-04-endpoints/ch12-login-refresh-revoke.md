---
id: ch12
title: 做登录、续期、退出
part: 4
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/internal/module/oauth/**
  - go.mod
  - go.sum
verify:
  - 'test -z "$(gofmt -l templates/profiles/saas-shard)"'
  - 'go vet ./templates/profiles/saas-shard/internal/module/oauth/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/internal/module/oauth/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/internal/module/oauth/...'
  - 'go test -race -count=1 ./templates/ ./templates/profiles/saas-shard/internal/module/oauth/... ./templates/profiles/saas-shard/cmd/app/'
  - 'go build ./...'
---

## 目标

`POST /oauth/token` 能用密码登录、用 refresh token 续期；`POST /oauth/revoke` 能退出。

## 背景

- 模块目录 `templates/profiles/saas-shard/internal/module/oauth/` 已经有第 1 章写的架子，也已注册。
- 表 `tenant_refresh_token` 在公共库。续期时先按哈希找到这一张，才知道是哪家租户，所以不经过 `idb`，直接用 `a.DB.MustDefault()`。列见 `templates/profiles/saas-shard/migrations/default/000005_…`。
- 要用的现成部分：`tenants.NewUsecase(a)`（`GetTenant`、`GetTenantByCode`、`Tenant.Usable`）、`account.NewUsecase(a)`（`FindForLogin`、`GetAccount`，租户从 ctx 取）、`internal/infra/iauth`。
- 找账号前先把租户放进 ctx：`mtenant.WithID(ctx, strconv.FormatUint(tenant.ID, 10))`。
- 配置段 `oauth`（`signing_secret`、`access_ttl`、`refresh_ttl`）已经在 `config/config.yaml.tmpl`，密钥来自环境变量 `OAUTH_SIGNING_SECRET`，开发用的值在 `.env.example.tmpl`。

### 从哪里搬

另一个仓库 `/Users/qc/workspace/dhb/drugate` 的 `0.1.x` 分支有做好的 MySQL 版，用 `git -C /Users/qc/workspace/dhb/drugate show 0.1.x:<路径>` 读，列文件用 `git -C /Users/qc/workspace/dhb/drugate ls-tree -r --name-only 0.1.x <目录>`。只读，不要切那个仓库的分支。

目录 `internal/module/oauth/`。

那边是旧写法（`XxxRequest`、`XxxReply`，校验在 `service`），搬过来要改成下面的约定。

和那边不同的地方：

- `data/accounts.go` 不搬：文件名过不了 `TestModuleLayout`，也用不上了。
- `chain_id` 存 26 个字符的 ULID 文本，不是二进制。
- 没有 `revoke_reason` 列。发现重放时记一条警告日志，带上租户 id、账号 id、`chain_id`，不带 token。
- 按 `grant_type` 分两种的判断从 `service` 挪到 `biz`。

### 分层的写法（仓库约定，照它写）

- 依赖方向 `entry → service → biz ← data`。每层的包文档只写在 `doc.go`；`biz/<名>.go` 放 `<名>Usecase`，`data/<名>.go` 放 `New<名>Repo`，`service/<名>.go` 放 `<名>Service`，`entry` 按调用方分 `http.go`、`cmd.go`。`TestModuleLayout` 检查这些。
- `service` 收 `<方法名>Input`，返回 `<资源>Output`，只转换类型，一个方法只调一个 usecase 方法。校验、整理、默认值都在 `biz`：收 `<方法名>Params`，返回业务对象，新的业务对象用工厂 `New<资源>` 造。`data` 收发业务对象，表的一行是私有的 `record`。
- 注释用中文，导出的标识符都有以名字开头的注释。错误信息、日志、测试名用英文。给用户看的话用 `mlang.T`，译文写在模块的 `translations/zh-CN.toml`。
- 时间一律 UTC、截到微秒，由 `biz` 的时钟给，测试能换掉它。
- 参考已有的写法：`templates/module/internal/module/product/`（分层）、`templates/profiles/saas/internal/module/book/`（经过 `idb` 读写）。

## 规则

- 登录收表单：`grant_type=password&tenant_code=GS000001&username=13800000000&password=…`。续期：`grant_type=refresh_token&refresh_token=…`。退出：`token=<refresh token>`。只从请求体取，不从地址里取。
- `username` 是手机号时先用 `icontact` 整理，整理不了就去首尾空格原样用。
- 先验密码，再看账号停用、租户停用、租户到期。租户或账号找不到时也拿假哈希验一次密码，花的时间差不多，试不出哪些账号存在。
- 每次登录开一条新的链。续期把旧的标成用过，在同一条链上发一对新的；旧的又拿来用，整条链作废。同一张同时续期两次，只有一个成功。
- 退出作废整条链。token 不认识、过期了也返回 200。
- access token 1 小时，refresh token 30 天。
- 成功返回 `access_token`、`token_type`（`Bearer`）、`expires_in`、`refresh_token`。失败是 400，`{"error", "error_description", "code", "request_id"}`；`error` 用 RFC 6749 的词，`code` 是 `INVALID_CREDENTIALS`、`ACCOUNT_DISABLED`、`TENANT_DISABLED`、`TENANT_EXPIRED`、`REFRESH_TOKEN_INVALID`、`VALIDATION_FAILED`。
- 响应都带 `Cache-Control: no-store`。

## 步骤

- [x] 12.1 加依赖 `github.com/oklog/ulid/v2`，写完代码后执行 `go mod tidy`，确认只多了它。
- [x] 12.2 `biz/token.go`：`TokenUsecase` 的 `IssueToken`（里面分登录和续期）、`Revoke`，接口 `RefreshTokenRepo`。
- [x] 12.3 `data/refresh_token.go`：`NewRefreshTokenRepo`，`Save`、`FindByHash`、`Rotate`、`RevokeChain`。`Rotate` 在一个事务里做，标成用过的 `UPDATE` 带条件“没用过、没作废”，没改到行就回滚。
- [x] 12.4 `service/token.go`、`entry/http.go`、译文。
- [x] 12.5 `module.go`：组装。启动时检查密钥至少 32 个字节、两个有效期大于 0；`a.Env` 是 `prod` 而密钥还是 `.env.example` 里那个时，启动失败并说明要换。
- [x] 12.6 测试：搬那边的用例，不减少；另加：密钥没换时 `prod` 起不来；登录名带空格、`+86` 也能登；重放后整条链都不能用，日志里没有 token。

## 不要做

- 不写鉴权中间件，不碰 `goods`：在第 13 章。
- 不做输错密码锁定、不限次。
- 不把“退出后 access token 立刻失效”做进来：退出后它最多还能用 1 小时。

## 怎么算做完

- 模块的测试：登录、续期、重放、退出、各种错误码都有用例。
- `go build ./...`：依赖加对了。
- `./cmd/app/`：模块能注册，配置能通过检查。
