# drugox 文档

简体中文 | [English](README.en.md)

按要做的事找文档。参考文档是各包目录里的 README，和代码放在一起、跟代码一起改；这里只做导航，另外放几篇跨包的指南（`guides/`）。指南里的命令在生成项目的根目录运行。

## 入门

| 要做什么 | 看哪里 |
| --- | --- |
| 安装命令行，运行第一个项目 | [快速开始](../README.md#快速开始运行图书示例)、[安装](../cmd/drugox/README.md#安装) |
| 选数据库、缓存、消息队列和租户库 | [选择运行能力](../README.md#选择运行能力)、[创建项目](../cmd/drugox/README.md#创建项目) |
| 跟着图书示例从基础学到多租户 | [图书示例](../README.md#图书示例) |
| 生成的应用只要部分自带命令 | [只要部分自带命令](../cmd/drugox/README.md#只要部分自带命令) |
| 先弄清各部分怎么配合 | [架构概览](architecture.md) |
| 遇到报错 | [常见问题](guides/troubleshooting.md) |

## 开发模块

| 要做什么 | 看哪里 |
| --- | --- |
| 生成模块，加消息队列、后台任务、多租户 | [开发业务模块](../README.md#开发业务模块)、[添加模块和迁移](../cmd/drugox/README.md#添加模块和迁移) |
| 在不同数据库、有租户库的项目里加模块；模块名、注册和配置的写法 | [在不同的项目里加模块](guides/modules-in-projects.md) |
| 给已经生成的模块加消息队列 | [给已有的模块加消息队列](guides/add-queue.md) |
| 让 AI 编程助手给已有的模块加接口、命令、任务或资源 | [让 AI 编程助手给已有的模块加功能](guides/ai-assistant.md) |
| 新模块调用别的模块 | [新模块调用 book 模块](guides/call-another-module.md) |
| 模块的名字、依赖、配置、路由、命令、任务和消费者 | [app：模块](../app/README.md#模块) |
| 写 HTTP 接口、校验输入、翻译提示 | [mhttpx](../mhttpx/README.md)、[mvalid](../mvalid/README.md)、[mlang](../mlang/README.md) |
| 改表结构、写迁移 | [迁移文件](../mmigrate/README.md#迁移文件)、[app：数据库迁移](../app/README.md#数据库迁移) |
| 读写缓存 | [mcache](../mcache/README.md) |

## 多租户

| 要做什么 | 看哪里 |
| --- | --- |
| 选共享库多租户还是独立库多租户 | [在不同的项目里加模块](guides/modules-in-projects.md)、示例 `saas` |
| 租户从请求怎么走到库 | [架构概览：租户从请求走到库](architecture.md#租户从请求走到库) |
| 从请求头、子域名取租户，检查用户能不能访问这个租户 | [app：租户](../app/README.md#租户)、[mtenant](../mtenant/README.md) |
| 按租户选库、登记新租户的库 | [mdb：多租户](../mdb/README.md#多租户)、[部署和运维：新租户的库](guides/deploy.md#新租户的库) |

## 消息队列和任务

| 要做什么 | 看哪里 |
| --- | --- |
| 配置连接、topic、生产者和消费组 | [mqueue：配置](../mqueue/README.md#配置) |
| 发送和消费，失败重试 | [发送](../mqueue/README.md#发送)、[消费](../mqueue/README.md#消费)、[失败处理](../mqueue/README.md#失败处理) |
| 查看、重放、跳过死信 | [mqueue：死信](../mqueue/README.md#死信)、[app：queue 命令](../app/README.md#queue-命令) |
| 写库和发消息都不丢 | 示例 `plus`（发件箱），见[图书示例](../README.md#图书示例) |
| 写后台任务、定时执行 | [mjob](../mjob/README.md)、[app：模块任务](../app/README.md#模块任务)、[job list 和 job run](../app/README.md#job-list-和-job-run) |

## 部署运维

| 要做什么 | 看哪里 |
| --- | --- |
| 从构建、配置到上线的完整步骤，多实例要注意的事 | [部署和运维](guides/deploy.md) |
| 把项目升级到新版本的 drugox | [升级 drugox](guides/upgrade.md) |
| 升级 v0.3.0 及更早生成的项目（`.drugox.yaml` 里只有 `profile`） | [升级 drugox：从 v0.3.0 及更早的版本升级](guides/upgrade.md#从-v030-及更早的版本升级) |
| 检查配置、看环境变量怎么取值 | [config check](../app/README.md#config-check)、[mconfig：环境变量](../mconfig/README.md#环境变量) |
| 执行迁移 | [migrate status 和 migrate up](../app/README.md#migrate-status-和-migrate-up) |
| 建 topic 和消费组，运行消费者 | [app：queue 命令](../app/README.md#queue-命令)、[mqueue：命令行](../mqueue/README.md#命令行) |
| 健康检查 | [app：健康检查](../app/README.md#健康检查) |
| 发布的程序只带部分命令，部署时用带全部命令的程序执行迁移 | [只挂需要的自带命令](../app/README.md#只挂需要的自带命令) |
| 日志的级别、通道和输出 | [mlog](../mlog/README.md) |
| 启动、迁移、消费时报错 | [常见问题](guides/troubleshooting.md) |

## 命令行

| 要做什么 | 看哪里 |
| --- | --- |
| `drugox` 的命令：创建项目、生成模块和迁移、示例列表 | [drugox 命令行](../cmd/drugox/README.md) |
| 应用自带的命令：serve、migrate、queue、job 等 | [app：命令行](../app/README.md#命令行) |
| 什么都不改，先看会做什么（`--dry-run`） | [预演](../cmd/drugox/README.md#预演) |
| 脚本里判断命令成功还是失败 | [退出码](../cmd/drugox/README.md#退出码) |
| 命令行显示中文还是英文 | [drugox：界面语言](../cmd/drugox/README.md#界面语言)、[app：命令行的语言](../app/README.md#命令行的语言) |

## 组件参考

| 组件 | 用途 |
| --- | --- |
| [app](../app/README.md) | 应用内核：注册模块，安排启动和关闭顺序，自带命令 |
| [mconfig](../mconfig/README.md) | 加载配置文件和环境变量 |
| [mlog](../mlog/README.md) | 基于 slog 按通道记录日志，一条日志写到多个输出 |
| [mdb](../mdb/README.md) | 按分组和连接管理数据库连接池，多个租户库可以共用连接池 |
| [mmigrate](../mmigrate/README.md) | 按数据库分组执行 SQL 迁移 |
| [mredis](../mredis/README.md) | 按名字管理 Redis 客户端，单机或集群 |
| [mcache](../mcache/README.md) | 按 bin 管理缓存，可以按租户隔离 |
| [mqueue](../mqueue/README.md) | 消息队列：发送、消费、重试和死信 |
| [mjob](../mjob/README.md) | 跑完就结束的任务，由系统定时任务调度 |
| [mhttpx](../mhttpx/README.md) | HTTP 处理器的统一写法，错误写成 problem details |
| [mvalid](../mvalid/README.md) | 按 `validate` 标签校验，提示语可翻译 |
| [mlang](../mlang/README.md) | 翻译界面文本，协商请求的语言 |
| [mtenant](../mtenant/README.md) | 识别请求里的租户 ID 的中间件 |
| [templates](../templates/README.md) | 脚手架的项目骨架、模块样板和图书示例 |

## 原理和设计

| 想了解什么 | 看哪里 |
| --- | --- |
| 各部分怎么配合，模块内怎么分层 | [架构概览](architecture.md) |
| 应用从启动到退出经过哪些阶段 | [app：生命周期](../app/README.md#生命周期) |
| 各组件有意不做的事 | [app](../app/README.md#不做的事)、[mqueue](../mqueue/README.md#不做的事)、[mdb](../mdb/README.md#不做的事)、[mjob](../mjob/README.md#不做的事) |
| 脚手架怎么从骨架生成项目和模块 | [templates：生成规则](../templates/README.md#生成规则) |
| 给 drugox 贡献代码的约定 | [AGENTS.md](../AGENTS.md)、[templates：修改后检查](../templates/README.md#修改后检查) |
