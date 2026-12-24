---
id: ch15
title: 写项目说明、教程第 9 章，更新仓库文档
part: 6
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/README.md.tmpl
  - templates/profiles/saas-shard/README.en.md.tmpl
  - templates/profiles/saas-shard/AGENTS.md.tmpl
  - templates/profiles/saas-shard/internal/infra/idb/doc.go
  - templates/README.md
  - templates/doc.go
  - AGENTS.md
  - README.md
  - README.en.md
  - docs/**
  - cmd/drugox/README.md
  - app/README.md
  - mtenant/README.md
verify:
  - 'go test -count=1 ./docs/ ./templates/ ./cmd/drugox/internal/cli/'
  - 'for f in AGENTS.md templates/README.md cmd/drugox/README.md docs/architecture.md docs/guides/deploy.md docs/guides/troubleshooting.md docs/tutorial/README.md docs/tutorial/README.en.md; do grep -q saas-shard "$f" || { echo "missing in $f"; exit 1; }; done'
  - 'test -f docs/tutorial/09-saas-shard.md && test -f docs/tutorial/09-saas-shard.en.md'
---

## 目标

照着生成项目的 README 就能注册三个商家、管商品。仓库里的文档不再说“只有 `saas` 有多租户”。

## 背景

- 文档的规矩在仓库 `AGENTS.md` 的“文档”一节：一件事只在一个地方写全；示例的运行步骤只写在 profile 的 `README.md.tmpl`；教程让读者照着它做，不抄一遍；中英文两份一一对应。`go test ./docs/` 检查链接、锚点和标题层级。
- profile 的 README 参考 `templates/profiles/saas/README.md.tmpl` 的结构。模板里只能用数据库、缓存、队列、自带命令这几种条件。
- 教程每篇的小节依次是目标、前提、步骤、进一步了解、相关概念，参考 `docs/tutorial/06-multitenancy.md`。

`saas-shard` 做了什么：

- 公共库放租户、账号、验证码、token、发号；业务库有多个，结构一样，每张表有 `tenant_id`，租户在哪个库记在 `tenant.db_name`。
- 接口：`POST /public/sms/send-code`、`POST /public/tenant/register`、`POST /oauth/token`、`POST /oauth/revoke`、`/goods`。
- 命令：`tenants database add|list|open|close`。
- 租户只从 token 来，不读请求头。模块要登录才能用时挂 `oauth.RequireLogin`。

## 步骤

- [x] 15.1 `README.md.tmpl`、`README.en.md.tmpl`：
  - “示例”：登记两个业务库、从日志里看验证码、注册三个商家、登录、管商品、看到互相隔离、续期、退出，每一步给命令和预期输出。写完用真的项目照着敲一遍（还没敲，留到统一验证时做）。所有命令都要先有 `.env` 或环境变量 `OAUTH_SIGNING_SECRET`，`migrate up` 也是，部署的说明里写上。
  - “租户”：两种分租户各自什么时候用；加一个业务库的步骤（建库、写配置、`make init`、重启全部进程、登记）。
  - “上线前要补的”：接短信服务、换 `OAUTH_SIGNING_SECRET`、输错密码锁定、按 IP 限次、清理过期的验证码和 token；退出后 access token 最多还能用 1 小时。
- [x] 15.2 `AGENTS.md.tmpl` 和 `internal/infra/idb/doc.go`：写清怎么把 `module new` 生成的模块改成放在业务库里，以 `goods` 为样子，逐个文件说改什么：迁移挪到 `migrations/business/` 并加 `tenant_id`、`Tenancy`、`rows()`、新建时填 `tenant_id`、挂 `RequireLogin`、测试换成 `idb/idbtest`。
- [x] 15.3 教程第 9 章 `docs/tutorial/09-saas-shard.md` 和 `.en.md`：为什么分公共库和业务库、注册怎么分库、请求怎么从 token 走到业务库。两份目录 `docs/tutorial/README.md`、`README.en.md` 各加一行；第 6 章末尾加一句指过来。
- [x] 15.4 仓库文档：
  - `AGENTS.md`：“多租户只在 `saas` 里”改成两个 profile 各是哪一种，补上 `iauth` 等包名的例子，点名说 `product`、图书模块不受影响。
  - `templates/README.md`：profile 表加一行；“现在名单里没有目录条目”改对。`templates/doc.go` 里还有没说到的补上。
  - `cmd/drugox/README.md` 的 profile 表、`docs/architecture.md` 的分组表和“租户从请求走到库”、`docs/guides/deploy.md` 的“新租户的库”（加一段：加业务库）、`docs/guides/troubleshooting.md`（加 `NO_DATABASE_AVAILABLE` 和 `idb.ErrDatabaseNotConfigured`）。
  - `app/README.md`、`mtenant/README.md` 里只提 `--profile saas` 的几处，按实际补上。
  - `docs/README.md`、根目录 `README.md`、`README.en.md`：三份一起加教程的入口。
- [x] 15.5 `grep -rn "只有.*saas\|只在.*saas" --include='*.md' --include='*.go' . | grep -v "^./\(.claude\|.drugox\)"` 过一遍，把不再对的改掉。

## 不要做

- 不在教程里抄一遍运行步骤。
- 不改 `docs/guides/upgrade.md`：新增 profile 不影响老项目。
- 不改代码的行为，发现代码不对就停下来告诉用户。

## 怎么算做完

- `./docs/`：链接有效，中英文对应。
- `./templates/`、`./cmd/drugox/internal/cli/`：改模板后仍能生成。
- 两条检查文件的命令：该提到它的文档都提到了，教程两份都在。
