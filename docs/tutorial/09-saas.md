# 第 9 章 SaaS 起点：注册、登录和多个业务库

简体中文 | [English](09-saas.en.md)

第 6 章的租户是人工开的，每个租户一个库。这一章换一种 SaaS：商家自己注册，好几家合用一个业务库，登录后用 token 管自己的商品。profile `saas` 就是这样一个起点，它不是图书示例。这一章用它看数据为什么这样分、注册时怎么给商家分库、请求怎么从 token 走到业务库，最后把自己的模块放进业务库。

## 目标

- 知道为什么分公共库和业务库，哪些数据放哪边。
- 知道注册时怎么分业务库。
- 知道请求怎么从 token 走到业务库，两家合用一个库时靠什么隔开。
- 加一个业务库。
- 把生成的模块放进业务库，接口要登录才能用。

## 前提

- 第 1、2 章：会生成项目，知道模块的四层。不用先读第 3～7 章。
- 默认用 SQLite，不需要外部服务：公共库是 `runtime/app.db`，业务库是 `runtime/shop_biz_01.db`、`runtime/shop_biz_02.db`。换数据库时加 `--db`。
- 这个 profile 的命令都要有环境变量 `OAUTH_SIGNING_SECRET`，它是签 token 的密钥。开发用的值在 `.env.example` 里，复制成 `.env` 就有了。

## 步骤

1. 生成项目并初始化：

   ```bash
   drugox new shop --profile saas --mod-path example.com/shop
   cd shop
   cp .env.example .env   # 不能省：没有签名密钥，make init 也会失败
   make init              # 在公共库和两个业务库里建表
   ```

2. 照生成项目 `README.md` 里“示例”一节的步骤跑一遍，留意这几处：
   - 商家 A、B 分到 `shop_biz_01`，C 分到 `shop_biz_02`；
   - A 的商品是 1，B 的是 2，C 的又是 1；
   - 拿别家的商品 ID 去查，返回 404，和不存在的商品一样；
   - 在请求头里写别家的租户 ID，看到的还是自己的商品。

3. 看数据怎么分。`migrations/` 下两个目录对应两种库：

   | 库 | 有几个 | 放什么 | 为什么 |
   | --- | --- | --- | --- |
   | 公共库 `migrations/default/` | 一个 | 租户、账号、验证码、refresh token、发号 | 登录时还不知道商家在哪个业务库；手机号、租户编号要全平台不重复 |
   | 业务库 `migrations/business/` | 好几个，结构一样 | 商品 | 随商家变多、变大，一个库放不下时再加一个 |

   和第 6 章的 `tenant-db` 比：`tenant-db` 每个租户一个库，隔得最开，租户多了库也多，建库、迁移都要跟着做。这里一个业务库放好几家，库的数量由你决定，代价是同一张表里有别家的行，每条查询都要带上 `tenant_id`。

4. 读代码：注册怎么分库。从 `internal/module/tenants/data/register.go` 的 `Register` 看起，它在公共库的一个事务里依次做这几件事：
   1. 用掉验证码；
   2. 挑一个业务库：登记过、收新租户、并且写在本进程配置里的，随机挑一个；
   3. 查手机号、租户编号有没有被占，没填编号时发一个，如 `GS000001`；
   4. 建租户，把挑中的库名写进 `tenant.db_name`；
   5. 建第一个账号，登录名是手机号。

   哪一步失败都整个回滚，验证码也没有用掉，可以接着用。注册不写业务库，所以一个事务就够了。

   哪些库收新租户，由命令 `tenants database` 决定，不在配置里：配置说的是连得上哪些库，登记说的是让不让新商家进来。一个都没有时，注册返回 503，错误码是 `NO_DATABASE_AVAILABLE`。

5. 读代码：请求怎么从 token 走到业务库。以 `GET /goods/1` 为例：

   ```text
   Authorization: Bearer <access token>
     → oauth.RequireLogin   验签名，查租户和账号能不能用，把租户 ID 放进 ctx 和日志字段
     → entry → service → biz
     → data 的 rows()       加上条件 tenant_id = 当前租户
     → idb.DB 的 Use        按租户 ID 查公共库的 tenant.db_name，切到那个业务库
   ```

   - 中间件由每个模块自己挂，见 `internal/module/goods/module.go`：`Requires` 写上 `oauth`，`Boot` 里取，`Routes` 里先 `r.Use` 再注册路由。
   - 租户只从 token 来。access token 有签名，客户端改不了里面的租户；第 6 章的请求头谁都能填，所以那里还要自己补鉴权。
   - 每个请求都查一次租户和账号，所以停用一家以后，它的下一次请求就进不来，不用等 token 过期。
   - `internal/infra/idb` 只选库，不加条件。隔开同一个库里几家商家的，是 `internal/module/goods/data/goods.go` 的 `rows()`。`goods_test.go` 的 `TestTenantIsolation` 检查同一个库、别的库里的商家都读不到、改不了、删不掉。

   数据怎么分租户，由模块 `data` 包里的常量 `Tenancy` 声明：`goods` 是 `idb.TenantShards`，在业务库；`account` 是 `idb.TenantRows`，在公共库，也按 `tenant_id` 分。

6. 加一个业务库 `shop_biz_03`：照生成项目 `README.md` 的“加一个业务库”一节做。做完执行：

   ```bash
   go run ./cmd/app tenants database list   # 多了 shop_biz_03，"configured": true，"tenant_count": 0
   ```

   登记放在最后一步：先登记的话，商家可能已经分到新库，而还没重启的进程不认识它，这家的请求会返回 500。

7. 把自己的模块放进业务库。生成一个发票模块：

   ```bash
   go tool drugox module new invoice      # 表在公共库，迁移在 migrations/default/，接口不用登录
   go doc ./internal/infra/idb            # “把模块改成放在业务库里”一节：每一步改哪几行
   ```

   每一步改哪几行、换成什么，写在包文档的这一节里，照着它改。这里只列每一步做什么：

   1. 迁移：从 `migrations/default/` 移到 `migrations/business/`，加上 `tenant_id` 列和索引。
   2. `data/data.go`：加上常量 `Tenancy`（`idb.TenantShards`）和接口 `DB`。
   3. `data/invoice.go`：加上 `rows()`，每条读写都从它开始；新建时填上 `tenant_id`。
   4. `module.go`：库换成 `idb.New(a.DB, data.Tenancy)`，挂上 `oauth.RequireLogin`。
   5. 命令行：命令里没有登录的人，也就没有租户，去掉它。
   6. 测试：`data` 包的测试换成用 `internal/infra/idb/idbtest`，补上租户互相隔离的测试。

   第 1 步移动文件的命令：

   ```bash
   f=$(ls migrations/default/*.invoice.sqlite.sql)
   mv "$f" "migrations/business/000002${f#*000006}"   # 000006_… 改成 000002_…
   ```

   都改完后检查、建表，再启动服务：

   ```bash
   make check     # 格式、vet、lint、单元测试
   make init      # 在每个业务库里建表
   make run
   ```

   用第 2 步里登录拿到的 token 试一下，`$A`、`$B` 过期了就重新登录：

   ```bash
   curl -s localhost:8080/invoices -H "Authorization: Bearer $A" --json '{"name":"Desk"}'   # 201
   curl -s localhost:8080/invoices -H "Authorization: Bearer $B"   # "total":0：B 看不到 A 的
   curl -s localhost:8080/invoices                                 # 401
   ```

## 进一步了解

- **上线前要补什么**：短信服务、签名密钥、输错密码锁定、按 IP 限次、清理过期数据，这个 profile 都没有做，见生成项目 `README.md` 的“上线前要补的”一节。
- **前端怎么续期**：refresh token 只能用一次。用掉后 10 秒内再来还会发一对新的，留给两个标签页同时续期和自动重试；过了 10 秒再来，这次登录就整个作废。前端要保证同一时刻只有一个续期请求。
- **登录不等于有权限**：`oauth.RequireLogin` 只管有没有登录、是哪一家，不管这个账号能做什么。角色和权限由项目自己加，当前账号用 `mhttpx.AccountFromContext` 取，见 [mhttpx：鉴权](../../mhttpx/README.md#鉴权)。
- **部署时加业务库**：只给新库执行迁移，见[部署和运维：新租户的库](../guides/deploy.md#新租户的库)。
- **几个业务库怎么共用一个连接池**：见 [mdb：多租户](../../mdb/README.md#多租户)。

## 相关概念

- [架构概览：租户从请求走到库](../architecture.md#租户从请求走到库)：两种多租户放在一起看。
- [第 6 章 多馆运营：多租户](06-multitenancy.md)：每个租户一个库。
- [排错](../guides/troubleshooting.md)：注册返回 503、请求返回 500 时先查什么。

上一章：[第 8 章 接入老系统：消费已有的 Kafka](08-existing-kafka.md) · 下一章：[第 10 章 企业微信机器人：用本机的 agent CLI 回答问题](10-wecom-bot.md)
