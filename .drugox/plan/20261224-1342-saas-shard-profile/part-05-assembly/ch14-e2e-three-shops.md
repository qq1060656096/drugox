---
id: ch14
title: 写端到端测试：三个商家互相看不到
part: 5
depends_on: [ch13]
status: done
touches:
  - cmd/drugox/e2e_saas_shard_test.go
  - cmd/drugox/e2e_test.go
verify:
  - 'test -z "$(gofmt -l cmd)"'
  - 'go vet -tags e2e ./cmd/drugox/'
  - 'go test -tags e2e -count=1 -timeout 30m -run "TestE2ESaaSShard|TestE2EMatrix" ./cmd/drugox/'
---

## 目标

从 `drugox new` 开始，真的生成一个 `saas-shard` 项目，编译、启动，走完注册、登录、管商品，确认三个商家互相看不到。

## 背景

- 端到端测试带标签 `e2e`。项目的生成、编译、启动、发请求都有现成的函数，在 `cmd/drugox/e2e_test.go`：`newProject`、`check`、`init`、`build`、`app`、`serve`、`expect`、`decode`、`waitFor`；服务的输出用 `s.output()` 取。写法照 `cmd/drugox/e2e_examples_test.go` 的 `TestE2ESaaS`。
- `call`、`expect` 发的是 JSON，`/oauth/token` 收的是表单，要在新文件里加一个发表单的函数。
- 验证码打在 `serve` 的日志里：文字是 `verification code`，属性有 `contact` 和 `code`。同一个号 60 秒只能发一次，所以每个商家用不同的手机号。
- 默认用 SQLite，公共库是项目目录里的 `runtime/app.db`，业务库是 `runtime/shop_biz_01.db`、`runtime/shop_biz_02.db`。配置在 `config/config.yaml`。
- 业务库要先登记才收新租户：`tenants database add <名字> --accept-new-tenant`，还有 `open`、`close`、`list`。注册时从收新租户的库里随机挑，所以要固定分到哪个库，就只开那一个。

## 步骤

- [x] 14.1 `TestE2ESaaSShard`：生成项目、`module new product`（确认能和别的模块共存）、`check`；先把 `.env.example` 复制成 `.env`（签名密钥是必填的），再 `init`、`build`。
- [x] 14.2 没有登记业务库时注册返回 503。登记 `shop_biz_01` 并开放，注册 A、B；关掉它，登记并开放 `shop_biz_02`，注册 C。`tenants database list` 显示两个库各有 2 家、1 家。
- [x] 14.3 三家各自登录，各建一个商品。每家的列表里只有自己的；拿别家的 `goods_id` 查、改、删都是 404。直接打开两个业务库的文件数行数，A、B 的在 `shop_biz_01`，C 的在 `shop_biz_02`。
- [x] 14.4 不带 token、乱写 token 是 401；A 的 token 加上请求头 `x-tenant-id` 写 C 的 id，看到的还是 A 的商品。
- [x] 14.5 续期后新的能用；旧的 refresh token 再用一次，整条链都不能续了。退出后不能再续期。
- [x] 14.6 直接改 `runtime/app.db`：停用 A，A 的请求变 403，B 不受影响；让 B 到期，B 也变 403。
- [x] 14.7 同一个手机号再注册一次返回 409（先等满 60 秒会让测试太慢：改库里那条验证码的 `created_at`）。
- [x] 14.8 `e2e_test.go` 的 `TestE2EMatrix` 加四组：`--profile saas-shard` 配 `mysql`（加 `--cache redis --queue kafka`）、`postgres`、`sqlserver`、`oracle`，各带一个 `product` 模块。

## 不要做

- 不改别的端到端测试。
- 不为了测试给应用加后门接口、加“固定验证码”的配置。

## 怎么算做完

- 三个商家的隔离、停用和到期、续期和退出，都在真的跑起来的项目上通过。
- 四种数据库的项目都能生成、编译。连真的库在第 16 章。
