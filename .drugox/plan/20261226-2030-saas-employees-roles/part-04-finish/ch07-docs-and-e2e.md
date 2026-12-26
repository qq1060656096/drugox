---
id: ch07
title: 更新项目说明和端到端测试
part: 4
depends_on: [ch05, ch06]
status: done
touches:
  - templates/profiles/saas/README.md.tmpl
  - templates/profiles/saas/README.en.md.tmpl
  - templates/profiles/saas/AGENTS.md.tmpl
  - templates/README.md
  - cmd/drugox/internal/cli/profile.go
  - cmd/drugox/internal/cli/profile_test.go
  - cmd/drugox/internal/cli/translations/zh-CN.toml
  - cmd/drugox/e2e_saas_test.go
verify:
  - go test ./templates/... ./cmd/drugox/... ./docs/
  - go test -tags e2e -run 'TestE2ESaaS$' ./cmd/drugox
---

## 目标

生成的项目的说明里讲清员工和角色；端到端测试走一遍；五种数据库都跑过。

## 背景

- `templates/profiles/saas/README.md.tmpl` 和 `README.en.md.tmpl` 要一一对应。里面有模块表（`apps`、`goods` 那张）和“示例”一节（注册三个商家 → 登录 → 管商品 → 互相看不到 → 开通应用 → 续期 → 退出），示例里的命令和输出要真跑过再写。
- `templates/profiles/saas/AGENTS.md.tmpl`：“分租户的模块”“入口”两处列着模块名和鉴权写法；要补：只给管理员的接口怎么挂 `roles.RequireAdmin`，别的模块的表在事务里用它的 `txn` 包。
- `templates/README.md` 第 18 行左右是 `saas` 那一行，列着模块链接。
- `cmd/drugox/internal/cli/profile.go` 里 `saas` 的一句话说明 `"SaaS starter: tenant sign-up, login, apps and goods"`（用 `mlang` 翻译），改成带上员工和角色；`profile_test.go` 断言着它。改完在 `cmd/drugox/internal/cli` 里执行 `go generate`，把 `translations/zh-CN.toml` 新增的空值填上（长说明那一段里也提到了这句，一起改）。模块名单（`Modules`）前面的章节已经改好了。
- `cmd/drugox/e2e_saas_test.go`：`TestE2ESaaS` 生成项目、起服务，注册三家，登录，管商品，`checkApps` 里用注册人开通应用（注册人现在是管理员，应该照常通过）。
- 端到端测试单独跑一套要几分钟，别和别的测试同时跑。

## 步骤

- [x] 7.1 改两份项目 README：模块表加 `roles`、`employees`；示例里在“开通应用”之前加一节“员工和角色”（建角色 → 建员工 → 分角色 → 员工登录 → 员工调管理接口得 403 → 停用）。写明自定义角色暂时不控制接口、员工不能改密码。改 `AGENTS.md.tmpl`
- [x] 7.2 改 `templates/README.md` 和 profile 的一句话说明
- [x] 7.3 `e2e_saas_test.go` 加 `checkEmployees`：注册人建角色、建员工、分角色；员工登录、能管商品、调 `/tenant/employees` 得 403；停用后 403；删除后登录失败；另一家看不到这家的员工和角色（404）
- [ ] 7.4 起临时容器，在 MySQL、PostgreSQL、SQL Server、Oracle 上各跑一遍 `go test -tags drugox_<库> ./templates/profiles/saas/...`（`IDB_TEST_<库>_DSN`），跑完删掉自己起的容器。不碰机器上别人的容器；Oracle 的 `processes` 默认不够，调到 800

## 不要做

- 不改 `docs/saas/`（第 8 章，和本章同时做）。
- 不改功能代码；发现缺陷时写清现象交回给对应章节。

## 怎么算做完

第一条是模板、生成器和文档链接的测试。第二条是端到端。7.4 的结果写在交付说明里：哪几种跑了、哪几种没跑成和原因。
