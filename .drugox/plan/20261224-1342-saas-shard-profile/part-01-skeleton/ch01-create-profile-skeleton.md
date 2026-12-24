---
id: ch01
title: 建 profile saas-shard 的骨架并登记
part: 1
depends_on: []
status: done
touches:
  - templates/profiles/saas-shard/**
  - templates/profiles_test.go
  - templates/doc.go
  - cmd/drugox/internal/cli/profile.go
  - cmd/drugox/internal/cli/new.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
  - cmd/drugox/internal/cli/profile_test.go
  - cmd/drugox/internal/cli/new_test.go
verify:
  - 'test -z "$(gofmt -l templates cmd)"'
  - 'go vet ./templates/... ./cmd/...'
  - 'go vet -tags drugox_mysql ./templates/profiles/saas-shard/... && go vet -tags drugox_postgres ./templates/profiles/saas-shard/... && go vet -tags drugox_sqlserver ./templates/profiles/saas-shard/... && go vet -tags drugox_oracle ./templates/profiles/saas-shard/...'
  - 'go test -count=1 ./templates/ ./templates/profiles/saas-shard/... ./cmd/drugox/internal/cli/'
  - 'go run ./cmd/drugox profile list | grep -q saas-shard'
---

## 目标

`drugox new shop --profile saas-shard` 能生成一个能编译、能启动的项目。五个模块和四个公共包都有架子，还没有业务。后面各章只往架子里填代码，不再改配置和对照名单。

## 背景

`saas-shard` 是一个 SaaS 项目的起点：一个公共库，加多个结构一样的业务库。商家注册时分到一个业务库，登录后拿 token 管自己的商品。

- 一个 profile 是 `templates/profiles/<名字>/` 下的一份完整项目，`drugox new` 整个复制。约定见仓库 `AGENTS.md` 的“profile 和模块样板”、`templates/README.md`、`templates/doc.go`。
- 以 `templates/profiles/lite` 为底子：它有数据库，没有队列的 topic，没有多租户。建业务库的脚本参考 `templates/profiles/saas/docker/`。
- `TestProfilesInSync`（`templates/profiles_test.go`）要求同一个路径的文件在各 profile 里一字不差。例外写进 `different`（内容不同）或 `only`（只有它有）。名单里过时的条目也算失败。
- `TestModuleLayout`（`templates/layout_test.go`）要求：每个模块都有 `entry` 包；每一层有 `doc.go`，包文档只写在那里；`biz/<名>.go` 里有 `type XUsecase struct`，`data/<名>.go` 里有 `func NewXRepo(`，`service/<名>.go` 里有 `type XService struct`。
- 生成器在 `cmd/drugox/internal/cli/profile.go` 登记 profile。界面文字用 `mlang.T`，原文是英文。
- 配置的顶层段只能是 `app/config.go` 里 `coreSections` 列出的，或者已注册的模块名。`tenant` 是保留的段名，所以租户模块叫 `tenants`。

### 模块（按注册顺序）

| 模块 | 管什么 | 依赖 |
|---|---|---|
| `verification` | 验证码 | 无 |
| `account` | 账号，没有自己的接口 | 无 |
| `tenants` | 租户、业务库的登记、注册 | `verification`、`account` |
| `oauth` | 登录、续期、退出、鉴权 | `account`、`tenants` |
| `goods` | 商品，在业务库里 | `oauth` |

### 公共包（`internal/infra/` 下，包名以 `i` 开头）

| 包 | 做什么 |
|---|---|
| `idb` | 按租户选库 |
| `iauth` | 密码的哈希、access token、refresh token |
| `icontact` | 整理手机号 |
| `isequence` | 发号 |

## 步骤

- [x] 1.1 执行 `git status --short mdb internal/mdbtest templates docs`。里面没提交的改动（`mdb` 的 oracle、sqlserver，`saas` 和 `standard-queue` 的 `notice`，`docs/guides/upgrade.md` 等）是用户自己的，用户已同意不动它们、直接开工：不改、不提交、不还原，提交时只按路径加自己的文件。复制 `lite` 不受影响：那里没有没提交的改动。
- [x] 1.2 把 `templates/profiles/lite` 复制成 `templates/profiles/saas-shard`，导入路径前缀换成新目录的。删掉 `internal/module/book` 和 `migrations/default/` 里图书的迁移；`migrations/queue/`、`internal/infra/idbtest/`、`docs/agent/`、`Makefile.tmpl` 等公共文件原样留着。
- [x] 1.3 建五个模块的架子：`module.go`（`Module()` 返回名字、`Requires`、翻译，先没有 `Boot`、`Routes`）、`entry`、`service`、`biz`、`data` 各一个 `doc.go`、空的 `translations/zh-CN.toml`。在 `cmd/app/main.go` 按上表的顺序注册。
- [x] 1.4 建四个公共包的架子，每个只有 `doc.go`，写清这个包将来做什么。
- [x] 1.5 写 `config/config.yaml.tmpl`，后面的章不再改它。在 `lite` 的基础上：
  - `database.default` 的注释改成“公共库”：租户、账号、验证码、发号都在这里。
  - 加 `database.business`，注释写清“业务库，结构都一样，每张表有 `tenant_id`；租户在哪个库记在公共库的 `tenant.db_name`”。SQLite 是两个连接 `shop_biz_01`、`shop_biz_02`，文件 `runtime/shop_biz_01.db`、`runtime/shop_biz_02.db`，连接串的参数照公共库的。别的数据库是一个连接 `cluster_1`，`dsn: "${DB_CLUSTER1_DSN}"`，`db_names: [shop_biz_01, shop_biz_02]`。写法照 `saas` 的 `database.tenant`。
  - 注释里写加一个业务库的步骤：建库，写进配置，执行 `make init`，重启全部进程，最后执行 `go run ./cmd/app tenants database add <库名> --accept-new-tenant`。
  - 加三段：`verification: {overseas_codes: []}`、`tenants: {default_time_zone: Asia/Shanghai}`、`oauth: {signing_secret: "${OAUTH_SIGNING_SECRET}", access_ttl: 1h, refresh_ttl: 720h}`，每项写注释。
  - 没有 `tenant:` 段，没有缓存 bin `tenant`：租户只从 token 来，不读请求头。
- [x] 1.6 写 `.env.example.tmpl`：加 `OAUTH_SIGNING_SECRET=drugox-dev-only-signing-secret-change-me-in-production`（注释：至少 32 个字节，上线前换掉）和 `DB_CLUSTER1_DSN`（照 `saas` 的）。MySQL 的连接串用 `loc=UTC`：表里的时间一律存 UTC。
- [x] 1.7 建业务库的脚本：`docker/mysql/01-business.sql.tmpl`、`docker/postgres/01-business.sql.tmpl`、`docker/oracle/01-business.sql.tmpl`，写法照 `saas` 的 `01-tenants.sql.tmpl`，库名换成 `shop_biz_01`、`shop_biz_02`；`docker/sqlserver/01-databases.sql.tmpl` 也建这两个库。`docker-compose.yml.tmpl` 照 `saas` 挂上脚本目录。
- [x] 1.8 `README.md.tmpl`、`README.en.md.tmpl`、`AGENTS.md.tmpl` 先改到不说错：去掉图书示例，写一句这个 profile 是什么。“初始化和运行”里不管用哪种数据库都先 `cp .env.example .env`。完整的说明由第 15 章写。`README.md.tmpl` 保留 `## 示例`，`README.en.md.tmpl` 保留 `## Example`。
- [x] 1.9 `templates/doc.go`：加常量 `BusinessGroup = "business"`（业务库的分组，profile `saas-shard` 的 `goods` 模块的迁移在这里），包文档里说到各 profile 的地方补上 `saas-shard`。
- [x] 1.10 `templates/profiles_test.go`：
  - `allProfiles` 加 `saas-shard`。
  - `different` 里这几项加上它：`config/config.yaml.tmpl`、`.env.example.tmpl`、`AGENTS.md.tmpl`、`docker-compose.yml.tmpl`、`docker/sqlserver/01-databases.sql.tmpl`。另加目录条目 `"internal/infra/idb/": {"saas-shard"}`，并改掉“现在名单里没有目录条目”那句注释。
  - `only` 里 `internal/infra/idb/` 加上它。另加 `internal/infra/iauth/`、`internal/infra/icontact/`、`internal/infra/isequence/` 和三个 `01-business.sql.tmpl`，都只有它有。
- [x] 1.11 `cmd/drugox/internal/cli/profile.go`：`profiles` 最后加 `{Name: "saas-shard", Modules: 五个模块, Queue: "none"}`；`title` 用 `SaaS starter: tenant sign-up, login and goods`；`covers` 用 `a shared database plus several business databases, sign-up, tokens and tenant isolation`。`profileCommand` 的长说明里“其余都是图书示例”这句改对。
- [x] 1.12 `cmd/drugox/internal/cli/new.go`：现在只有不是 SQLite、或者有 docker compose 时才在“下一步”里提示 `cp .env.example .env`。这个项目的签名密钥是必填的环境变量，默认的 SQLite 项目不复制 `.env` 就启动不了。给 `profile` 加一个字段 `NeedsEnv`（项目有必填的环境变量），是真时也提示；只有 `saas-shard` 是真。同一个文件的帮助文字：说完 `--profile saas` 后补一句，要多个租户合用几个业务库、带注册登录时从 `--profile saas-shard` 开始。
- [x] 1.13 执行 `go generate ./cmd/drugox/internal/cli`，把 `translations/zh-CN.toml` 里新增的空值填上译文。
- [x] 1.14 测试：`profile_test.go` 的个数改成 8、可选名单加上它、`TestResolveStack` 加一条；`new_test.go` 的 `TestNewProfiles` 跳过它（那里都是图书模块的断言），另写 `TestNewSaaSShard`：默认生成 SQLite 项目，检查五个模块都注册了、有 `internal/infra/idb`、配置里有 `business` 分组和三个模块的段、没有 `tenant:` 段、没有剩下的模板标记，“下一步”里有 `cp .env.example .env`；再用 `--db mysql` 检查 `docker/mysql/01-business.sql` 和 `db_names`。

## 不要做

- 不写任何业务代码，不写表。
- 不改别的 profile 和 `templates/module/`。
- 不加生成器参数，模板里不加按 profile 判断的条件。
- 不改仓库的 README、`docs/`、`AGENTS.md`：由第 15 章一起改。

## 怎么算做完

- `gofmt`、`go vet`：代码能编译，四种数据库标签下也能编译。
- `./templates/`：文件和对照名单对得上，模块的文件组织合规。
- `./templates/profiles/saas-shard/...`：架子项目自己的测试通过，包括用 `.env.example` 校验配置的 `TestConfig`。
- `./cmd/drugox/internal/cli/`：能生成这个 profile，译文没有漏。
- `profile list`：列表里看得到它。
