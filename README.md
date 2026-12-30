# drugox 0.4.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。生成项目时按需选择业务库、缓存、消息队列和要不要多租户；默认组合不依赖任何外部服务。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 安装

需要 Go 1.27 或更高版本，以及 C 编译器（SQLite 驱动用 cgo）：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

第一次编译生成的项目要 2 GB 以上的空闲内存，小内存的机器和 CI 见[编译时报 signal: killed](docs/guides/troubleshooting.md#编译时报-signal-killed)。

第一次来，先看[从小项目到大项目](docs/grow/README.md)：一家小店怎么一步步长成大项目。

想从头学，从[教程第 1 章](docs/tutorial/01-run.md)开始：生成图书示例项目，用命令行和 HTTP 跑起来。

## 教程

[教程](docs/tutorial/README.md)前七章围绕一个图书馆，从运行第一个项目讲到上线；后四章各讲一个场景，都可以单独读：

- [第 1 章 安装并运行图书馆](docs/tutorial/01-run.md)：安装命令行，生成并运行项目。
- [第 2 章 写自己的模块：书评](docs/tutorial/02-module.md)：`module new`，新建迁移，调用别的模块，让 AI 编程助手加功能。
- [第 3 章 批量导入：消息队列](docs/tutorial/03-queue.md)：发送和消费，幂等，重试和死信，`--with-queue`。
- [第 4 章 借阅：事务和并发](docs/tutorial/04-transactions.md)：事务，带条件的更新防超借，在事务里改别的模块的表。
- [第 5 章 可借提醒：发件箱和后台任务](docs/tutorial/05-outbox.md)：发件箱，补发任务，按读者去重，`--with-job`。
- [第 6 章 多馆运营：多租户](docs/tutorial/06-multitenancy.md)：租户识别，按租户选库，开新馆，把模块改成分租户。
- [第 7 章 上线](docs/tutorial/07-ship.md)：构建镜像，检查配置，执行迁移，启动服务，优雅关闭。
- [第 8 章 接入老系统：消费已有的 Kafka](docs/tutorial/08-existing-kafka.md)：从空项目（profile `empty`）生成一个只消费消息的模块，调用内网接口，重试、死信和重放。
- [第 9 章 企业微信机器人：用本机的 agent CLI 回答问题](docs/tutorial/09-wecom-bot.md)：在终端里问，接进企业微信，换资料，换 agent CLI，上线时换账号执行 CLI。
- [第 10 章 从小项目到大项目](docs/grow/README.md)：跟着一家小店，遇到什么问题就加什么，自己写的业务代码大约 100 行。单独的示例，第一次来可以先看：
  - [1. 小店开张](docs/grow/01-small.md)：生成项目和第一个模块，增删改查不用写。
  - [2. 有了老用户](docs/grow/02-versions.md)：加 `/v2` 接口，老接口照常能用。
  - [3. 逛的人多了](docs/grow/03-cache.md)：给项目加上缓存，查商品先读缓存。
  - [4. 开始接单](docs/grow/04-queue.md)：加上消息队列，订单和发货两个模块靠消息协作。
  - [5. 一个实例不够了](docs/grow/05-scale.md)：换成 MySQL 和 Redis，开几个实例。
- [第 11 章 从零做一个 SaaS](docs/saas/README.md)：从安装开始，用 profile `saas` 做一个给很多商家用的商城后台，不用先看前面的章：
  - [1. 把项目跑起来](docs/saas/01-run.md)：安装，生成项目，看清楚公共库、业务库和八个模块。
  - [2. 商家注册](docs/saas/02-register.md)：登记业务库，用手机号注册三家，分到两个库。
  - [3. 登录](docs/saas/03-login.md)：拿 token，续期，退出，停用一家。
  - [4. 商品：各管各的](docs/saas/04-goods.md)：同一张表里的两家互相看不到，请求怎么从 token 走到自己的数据。
  - [5. 加自己的模块：客户](docs/saas/05-module.md)：生成模块，放进业务库，登录后才能用。
  - [6. 开通应用](docs/saas/06-apps.md)：把客户做成应用，开通了才能用，收费的由平台开通。
  - [7. 员工和角色](docs/saas/07-employees.md)：给店员开账号，只有管理员能管员工和开通应用。
  - [8. 加一个业务库](docs/saas/08-database.md)：老库快满时加新库，新商家分到新库。
  - [9. 上线](docs/saas/09-ship.md)：换成 MySQL，换掉密钥，开两个实例，上线前要补什么。
- [profile](cmd/drugox/README.md#创建项目)：`drugox new --profile` 能选的九种项目。`empty` 是没有业务模块的空项目，不写 `--profile` 时就是它；`hello` 是最小的项目，只有 HTTP、配置、日志和多语言，没有数据库；`saas` 是 SaaS 项目的起点，带租户注册、登录、员工和角色、应用开通和商品；`wecom-bot` 是企业微信机器人，执行本机的 agent CLI 回答问题；其余五个是图书示例，按顺序从基础入门讲到多租户。运行步骤写在生成项目的 `README.md` 里。

## 组件参考

每个包目录里的 README 讲这个包怎么用。函数和类型的说明看 `go doc` 或 pkg.go.dev。

| 组件 | 管什么 |
| --- | --- |
| [drugox 命令行](cmd/drugox/README.md) | 生成项目、模块和迁移，只在开发时用 |
| [app](app/README.md) | 应用内核：注册模块，安排启动和关闭顺序，自带命令（`serve`、`migrate`、`queue`、`job` 等） |
| [mconfig](mconfig/README.md) | 加载配置文件和环境变量 |
| [mlog](mlog/README.md) | 基于 slog 按通道记录日志，一条日志写到多个输出 |
| [mdb](mdb/README.md) | 按分组名和连接名管理连接池，通过上下文传递数据库会话和事务，支持多个租户库共用连接池 |
| [mmigrate](mmigrate/README.md) | 按数据库分组执行 SQL 迁移 |
| [mredis](mredis/README.md) | 按名字管理 Redis 客户端，单机或集群 |
| [mcache](mcache/README.md) | 按 bin 管理缓存，可以按租户隔离 |
| [mqueue](mqueue/README.md) | 消息队列：发送、消费、重试和死信 |
| [mjob](mjob/README.md) | 跑完就结束的任务，由系统定时任务调度 |
| [mhttpx](mhttpx/README.md) | HTTP 处理器的统一写法，错误写成 problem details；挂静态文件目录 |
| [mvalid](mvalid/README.md) | 按 `validate` 标签校验，提示语可翻译 |
| [mlang](mlang/README.md) | 翻译界面文本，协商请求的语言 |
| [mtenant](mtenant/README.md) | 识别请求里的租户 ID 的中间件 |

## 运维

- [部署和运维](docs/guides/deploy.md)：构建、配置、部署顺序、健康检查、多实例、新租户的库。
- [升级 drugox](docs/guides/upgrade.md)：把项目升级到新版本的 drugox。
- [常见问题](docs/guides/troubleshooting.md)：安装、编译、启动、迁移、多租户、消息队列时的报错。

## 原理

- [架构概览](docs/architecture.md)：各部分怎么配合，模块内怎么分层，租户怎么从请求走到库。
- 各组件有意不做的事：[app](app/README.md#不做的事)、[mdb](mdb/README.md#不做的事)、[mcache](mcache/README.md#不做的事)、[mqueue](mqueue/README.md#不做的事)、[mjob](mjob/README.md#不做的事)、[mhttpx](mhttpx/README.md#不做的事)、[mlang](mlang/README.md#不做的事)、[mlog](mlog/README.md#不做的事)、[mredis](mredis/README.md#不做的事)、[mtenant](mtenant/README.md#不做的事)。

## 参与开发

- [AGENTS.md](AGENTS.md)：代码、注释、文档的约定。
- [templates](templates/README.md)：各个 profile 和模块样板放在哪、怎么生成，改了以后怎么检查。
- 提交前在仓库根目录运行 `go test ./...`。推送到 GitHub 后，[CI](.github/workflows/ci.yml) 还会检查格式，跑 `go vet` 和端到端测试。

## 求助

先查[常见问题](docs/guides/troubleshooting.md)。没有找到答案，或者发现了 bug，到 [GitHub Issues](https://github.com/qq1060656096/drugox/issues) 提问，写上 `drugox version` 和 `go version` 的输出，以及能复现问题的步骤。

## 许可证

[Apache License 2.0](LICENSE)
