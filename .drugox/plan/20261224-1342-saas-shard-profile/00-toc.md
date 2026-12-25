# 新增 profile saas-shard：公共库 + 多个业务库，从租户注册登录开始

## 目标

做完后：

- `drugox new shop --profile saas-shard` 得到一个能直接运行的 SaaS 项目。默认用 SQLite，不需要任何外部服务；`--db` 选 MySQL、PostgreSQL、SQL Server、Oracle 都能用。
- 商家用手机号收验证码、注册。注册时系统分给它一个业务库，建好第一个账号，返回租户编号。
- 商家用租户编号、登录名、密码登录，拿到 access token 和 refresh token；能续期，能退出。
- 带着 token 管自己的商品。三个商家 A、B、C：A、B 在同一个业务库，C 在另一个，互相看不到商品。
- `go test ./...`、五种数据库标签下的 `./templates/...`、端到端测试全部通过。

## 现状

**影响面**

- 一个 profile 就是 `templates/profiles/<名字>/` 下的一份完整项目，`drugox new` 整个复制。加一个的步骤写在 `templates/README.md` 的“加一个 profile”。
- 生成器在 `cmd/drugox/internal/cli/profile.go` 登记每个 profile 的名字、模块、标题和说明。文字要翻译，译文在同目录的 `translations/zh-CN.toml`。
- 多租户现在只有 `saas` 有：`templates/profiles/saas/internal/infra/idb` 按请求头里的租户找库 `tenant_<id>`，不查租户表。
- 注册登录的底子在另一个仓库 `/Users/qc/workspace/dhb/drugate` 的 `0.1.x` 分支：四个模块 `verification`、`account`、`tenants`、`oauth`，只支持 MySQL。那个仓库现在检出的是别的分支，用 `git -C /Users/qc/workspace/dhb/drugate show 0.1.x:<路径>` 读，不要切分支。
- 表结构来自 `/Users/qc/Downloads/schema-full.sql`（MySQL 写法）。需要的部分已经抄进第 2 章，做的时候不用再看那个文件。

**怎么接起来的**

- 模块在 `cmd/app/main.go` 的 `options()` 里注册，按顺序启动，被依赖的排在前面。
- 模块在 `Boot` 里按 data → biz → service 组装，在 `Routes` 里挂接口；别的模块用它时调它导出的 `NewUsecase(a)`。
- 迁移在 `migrations/<分组>/`，分组名就是 `config/config.yaml` 里 `database` 下的名字。
- 没有挂“全应用中间件”的地方，鉴权挂在每个模块自己的路由上。框架给了 `mhttpx.BearerAuthenticator`、`Authenticate`、`RequireAuth`（`mhttpx/auth.go`）。

**测试现状**（2026-12-24 在提交 31a2037 加工作树里的改动上跑过前两条，都通过）

- `go test ./templates/ ./docs/`：`TestProfilesInSync` 要求同路径的文件在各 profile 里一字不差，例外写在 `templates/profiles_test.go` 的 `different`、`only`；`TestModuleLayout` 检查模块的文件组织；`./docs/` 检查链接和中英文对应。
- `go test ./cmd/drugox/internal/cli/`：生成器的单元测试，写死了“7 个 profile”“只有 saas 有 idb”。
- `go test ./templates/profiles/<名字>/...`：项目自己的测试，默认 SQLite。加标签 `drugox_mysql`、`drugox_postgres`、`drugox_sqlserver`、`drugox_oracle` 换数据库，没设 `IDB_TEST_<数据库>_DSN` 时连库的测试跳过。
- `go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/`：端到端测试，生成项目、编译、真的跑起来。写计划时没跑。

**好几处都要动的文件**

| 文件 | 哪几章改 |
|---|---|
| `templates/profiles_test.go` | 第 1、2 章 |
| `cmd/drugox/internal/cli/new_test.go` | 第 1、2 章 |
| `go.mod`、`go.sum` | 第 4、12 章 |
| `internal/module/tenants/**` | 第 9、11 章 |
| `internal/module/oauth/**` | 第 12、13 章 |
| `internal/module/goods/**` | 第 10、13 章 |
| `config/config.yaml.tmpl`、`.env.example.tmpl` | 只有第 1 章，一次写全 |

同一个文件的几章都分在不同的篇，不会同时改。

## 确认过的结论

1. 名字 `saas-shard`，支持五种数据库，业务只做商品。
2. 两种分租户同时有：公共库里的账号表按 `tenant_id` 分；业务库有多个、结构一样，每张表也有 `tenant_id`，租户在哪个库记在公共库 `tenant.db_name`。
3. 表结构以用户的文档为准。这一版去掉 `connection` 表和 `business_database.connection_id`、`sequence` 里和日期、周期有关的列。
4. 登录沿用 `/oauth/token`、`/oauth/revoke`：收表单，错误是 OAuth 的格式。注册和发验证码在 `/public/` 下，收 JSON，错误是 problem+json。
5. 自己填的租户编号不许是“GS 加数字”，和系统发的号永远不会相撞。
6. 第一版不做输错密码锁定、不按 IP 限次，写在项目 README 的“上线前要补的”里。
7. 教程加第 9 章，中英文各一份。
8. 开工前，工作树里那批没提交的改动（`mdb/`、`internal/mdbtest/`、`docs/guides/upgrade.md`、`saas` 和 `standard-queue` 的 `notice` 等）由用户先提交。它们不属于这个计划。

**这次不做**：角色、操作日志、外部账号、找回密码、邮箱注册、邀请成员、真的发短信、订单、消息和后台任务、运行时加数据库连接、业务库之间搬租户。

## 写计划时定的细节（确认时没讲到）

- 业务库的分组叫 `business`，两个库叫 `shop_biz_01`、`shop_biz_02`。
- 新目录以 `lite` 为底子复制，不是 `saas`：`lite` 没有队列的 topic 和请求头识别租户，要删的少。`idb` 重写，只借 `saas` 的写法。
- `drugate` 里只适合 MySQL 的三处改成五种库都行的写法：发号用一条 `UPDATE` 占住那一行再读；验验证码先占一次输错次数再比；注册撞了唯一键就让整个事务回滚，再到事务外查是谁撞的。
- 因为撞了就回滚，注册不再“换下一个号再试”，也不重做死锁。第 16 章在真实数据库上跑并发注册，报死锁时再加。
- 登录的签名密钥是必填的环境变量，所以默认的 SQLite 项目也要先 `cp .env.example .env`。生成器现在不提示这一步，第 1 章补上。
- 一个业务库都不收新租户时，注册返回 503，不建没有业务库的租户。

# 目录

## 第1篇 骨架

### 第1章 建 profile saas-shard 的骨架并登记
- 1.1 确认工作树干净
- 1.2 复制 `lite`，去掉图书模块
- 1.3 五个模块的架子
- 1.4 四个公共包的架子
- 1.5 配置，一次写全
- 1.6 环境变量
- 1.7 建业务库的脚本
- 1.8 说明文件先改到不说错
- 1.9 `templates/doc.go` 加 `BusinessGroup`
- 1.10 登记到对照名单
- 1.11 登记到生成器
- 1.12 `new` 提示复制 `.env`，补帮助文字
- 1.13 补译文
- 1.14 生成器的测试

## 第2篇 公共部分

### 第2章 写五种数据库的迁移
- 2.1 公共库的五个迁移
- 2.2 业务库的商品表
- 2.3 可以为空的唯一键
- 2.4 测试迁移和约束
- 2.5 登记到对照名单
- 2.6 生成器的测试

### 第3章 让 idb 按 db_name 选库（依赖第2章）
- 3.1 三种 `Tenancy`
- 3.2 查租户表、切库
- 3.3 租户 id 的规则
- 3.4 两种错误分开
- 3.5 列出业务库
- 3.6 包文档
- 3.7 测试用的 `idbtest`
- 3.8 测试

### 第4章 写 iauth：密码和 token
- 4.1 加依赖
- 4.2 密码
- 4.3 access token
- 4.4 refresh token
- 4.5 搬测试

### 第5章 写 icontact：整理手机号
- 5.1 搬代码
- 5.2 错误里不带号码
- 5.3 搬测试

### 第6章 写 isequence：发号（依赖第2章）
- 6.1 建号段、领号的接口
- 6.2 用一条 `UPDATE` 占住再读
- 6.3 写明使用的规矩
- 6.4 并发和回滚的测试

## 第3篇 各管各的表

### 第7章 写 verification 模块：发验证码、验验证码
- 7.1 业务规则
- 7.2 验验证码：先占一次再比
- 7.3 数据层
- 7.4 把验证码打在日志里
- 7.5 在别人的事务里用掉验证码
- 7.6 接口
- 7.7 组装
- 7.8 测试

### 第8章 写 account 模块：找账号、建账号
- 8.1 业务规则
- 8.2 数据层
- 8.3 在别人的事务里建账号
- 8.4 领编号
- 8.5 组装
- 8.6 测试

### 第9章 写 tenants 模块：查租户、登记业务库
- 9.1 查租户
- 9.2 编号存大写
- 9.3 业务库的登记
- 9.4 数据层和 `service`
- 9.5 命令行
- 9.6 组装
- 9.7 测试

### 第10章 写 goods 模块：商品
- 10.1 业务规则
- 10.2 数据层
- 10.3 `service` 和接口
- 10.4 组装，先不挂路由
- 10.5 测试

## 第4篇 接口

### 第11章 做租户注册，并分配业务库
- 11.1 业务规则
- 11.2 注册的事务
- 11.3 撞了唯一键怎么办
- 11.4 接口和组装
- 11.5 测试

### 第12章 做登录、续期、退出
- 12.1 加依赖
- 12.2 业务规则
- 12.3 数据层
- 12.4 接口
- 12.5 组装和启动检查
- 12.6 测试

## 第5篇 接起来

### 第13章 加鉴权中间件，挂到商品接口
- 13.1 验 token、看租户和账号
- 13.2 中间件
- 13.3 导出给别的模块用
- 13.4 挂到商品
- 13.5 测试

### 第14章 写端到端测试：三个商家互相看不到（依赖第13章）
- 14.1 生成、编译
- 14.2 注册并分库
- 14.3 登录和隔离
- 14.4 拒绝没登录的
- 14.5 续期和退出
- 14.6 停用和到期
- 14.7 重复注册
- 14.8 组合矩阵

## 第6篇 收尾

### 第15章 写项目说明、教程第 9 章，更新仓库文档
- 15.1 项目的 README
- 15.2 项目的 `AGENTS.md` 和 `idb` 包文档
- 15.3 教程第 9 章
- 15.4 仓库文档
- 15.5 找出过时的说法

### 第16章 在真实数据库上验证，做全量检查（依赖第15章）
- 16.1 数据层测试
- 16.2 Oracle 的客户端
- 16.3 完整项目走一遍
- 16.4 并发注册
- 16.5 修问题、补测试
- 16.6 全量检查
- 16.7 告诉用户结果
