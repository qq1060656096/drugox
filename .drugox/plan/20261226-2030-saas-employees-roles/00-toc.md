# saas：租户管理员工和角色

开发分支：`0.4.x`。只改 `templates/profiles/saas`，以及生成器里列模块名单的几处和 `docs/saas/` 教程。

## 目标

做完以后，用 `drugox new --profile saas` 生成的项目里：

1. 注册一家租户，注册人自动是管理员（分到系统角色 `admin`），并有一行员工资料。
2. 管理员在 `/tenant/employees` 下增删改查员工：建员工时同时建登录账号；能停用、启用、删除、给员工分角色。员工能用自己的登录名和密码登录。
3. 管理员在 `/tenant/roles` 下增删改查自定义角色。
4. 不是管理员的账号调上面的接口得到 403；应用的开通、启用、停用也只有管理员能调。
5. 一家租户任何时候都至少有一个启用的管理员。

全部做完后，在仓库根目录这些命令都返回 0：

```bash
go test ./templates/... ./cmd/drugox/... ./docs/
go test -tags e2e -run 'TestE2ESaaS$' ./cmd/drugox
```

## 现状

路径都相对 `templates/profiles/saas/`。

| 弄清的事 | 情况 |
|---|---|
| 影响面 | `internal/module/account` 只能按登录名、ID 找账号和建账号（`txn/txn.go`），没有停用、删除，也没有接口。`internal/module/tenants/data/register.go` 注册时在一个事务里建租户和第一个账号，没有角色、姓名。`internal/module/oauth` 每次请求都查账号状态（`biz/auth.go`），只认登录不认角色。`internal/module/apps/entry/http.go` 的开通、启停任何登录账号都能调 |
| 怎么接起来 | `cmd/app/main.go` 的 `options()` 按依赖顺序列模块。模块在 `module.go` 的 `Boot` 里组装，`Routes` 里挂中间件和路由。别的模块的表不直接读写：事务里用它的 `txn` 包（如 `account/txn`），查询用它的 `NewUsecase` |
| 测试现状 | SQLite 下 `go test ./templates/profiles/saas/...`。连库测试用 `internal/infra/idb/idbtest`（`Open` 建一个公共库两个业务库，`Seed` 放三家租户，`Context` 带上租户）。装起全部模块的测试在 `internal/module/goods/module_test.go`，里面的 `TestRoutesRequireLogin` 检查接口有没有漏挂登录。迁移的测试在 `migrations/schema_test.go`。端到端测试在 `cmd/drugox/e2e_saas_test.go`（标签 `e2e`）。另外四种数据库用构建标签 `drugox_mysql`、`drugox_postgres`、`drugox_sqlserver`、`drugox_oracle` 加环境变量 `IDB_TEST_*_DSN` |
| 好几处都要动的文件 | `cmd/app/main.go`、`internal/module/goods/module_test.go`、`cmd/drugox/internal/cli/{profile.go,profile_test.go,new_test.go}`、`migrations/schema_test.go` |

## 确认过的结论

提出人 2026-12-26 确认：

1. 员工单独一张表 `tenant_employee`，只放姓名、手机号、邮箱、职务，不放工号、性别。
2. 这次不做权限点：只有系统角色 `admin` 有实际作用，员工和角色接口（连查看）只给管理员；**自定义角色能建、能分给员工，但暂时不控制任何接口**。
3. 给员工分角色一起做，多一张表 `tenant_account_role`。
4. 应用的开通、启停一起收紧成只有管理员。
5. 删员工时员工和账号一起软删；角色是真删，还分给人的角色不让删。
6. 密码由管理员在建员工时填，员工暂时不能改，也没有重置。
7. SaaS 教程加一章“员工和角色”（中英文）。

角色表 `tenant_role` 用提出人贴的结构（见第 1 章）。

这次不做：权限点和资源表；应用角色（`type=3`，要先有 `app_role` 表，列照建、先不用）；外部账号和外部角色；改密码、重置密码、默认密码、离职流程、`/me` 接口；给已经注册过的租户补管理员（0.x 不考虑旧数据）。

### 写计划时定下的细节

下面几条没单独问过，是照项目现有写法定的，审计划时可以改：

- 手机号、邮箱只是联系方式，不要求租户内唯一。
- 登录名不用另传类型：像手机号的按手机号整理（和登录时的整理一样），带 `@` 的按邮箱，其余是自己起的名字。
- 停用只记在账号上（`tenant_account.status`），员工表不另设状态。
- 角色编码只收小写字母、数字、下划线、横线，最长 64；`admin` 保留。
- 不能停用、删除自己，也不能改自己的角色；加上按租户加锁，就保证至少剩一个管理员。
- 系统角色的名字不存库，返回时按请求语言给 `Administrator`／“管理员”。

## 接口一览

| 接口 | 做什么 |
|---|---|
| `GET /tenant/roles` | 角色列表（不分页） |
| `POST /tenant/roles` | 建自定义角色 |
| `GET /tenant/roles/{id}`、`PUT`、`DELETE` | 看、改、删 |
| `GET /tenant/employees` | 员工分页列表 |
| `POST /tenant/employees` | 建员工和他的登录账号 |
| `GET /tenant/employees/{id}`、`PUT`、`DELETE` | 看、改、删 |
| `POST /tenant/employees/{id}/disable`、`/enable` | 停用、启用 |
| `PUT /tenant/employees/{id}/roles` | 整体替换他的角色 |

全部要登录，而且只有管理员能调。

# 目录

## 第1篇 打底

### 第1章 建角色和员工的三张表
- 1.1 写 `roles` 模块的迁移（`tenant_role`、`tenant_account_role`），五种数据库
- 1.2 写 `employees` 模块的迁移（`tenant_employee`），五种数据库
- 1.3 补迁移测试和生成器的迁移清单断言

### 第2章 账号能停用、启用、删除，并作废它的登录
- 2.1 `account/txn` 加改状态、软删、查是否启用
- 2.2 `account` 加按一批 ID 找账号
- 2.3 `oauth/txn` 加作废一个账号的全部 refresh token

## 第2篇 两个新模块

### 第3章 roles 模块
- 3.1 业务规则和仓储：角色增删改查、查账号分了哪些角色、是不是管理员
- 3.2 事务包 `roles/txn`：加锁、建系统角色、分配、摘除
- 3.3 应用层、HTTP 接口、管理员中间件
- 3.4 装进项目和生成器的模块名单

### 第4章 employees 模块（依赖第3章）
- 4.1 业务规则和仓储：员工增删改查
- 4.2 停用、启用、删除、分角色
- 4.3 应用层和 HTTP 接口
- 4.4 装进项目和生成器的模块名单

## 第3篇 接进现有流程

### 第5章 注册时建管理员和注册人的员工资料
- 5.1 注册请求加可选的 `name`
- 5.2 注册事务里建系统角色、分配、建员工
- 5.3 从注册走到员工接口的测试

### 第6章 应用的开通和启停只给管理员
- 6.1 三个写接口挂管理员中间件
- 6.2 补 403 的测试

## 第4篇 收尾

### 第7章 更新项目说明和端到端测试
- 7.1 项目 README（中英文）和 `AGENTS.md.tmpl`
- 7.2 `templates/README.md` 和生成器里 profile 的一句话说明
- 7.3 端到端测试走一遍员工和角色
- 7.4 在另外四种数据库上跑一遍

### 第8章 SaaS 教程加一章“员工和角色”
- 8.1 写中文章节，原第 7、8 章顺延
- 8.2 写英文章节
- 8.3 同步目录、首页和别处的链接，从头跑一遍
