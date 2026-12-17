# drugox 文档

这里是 drugox 0.3.x 文档的入口。每件事只在一个地方写全；文中的命令都在生成项目的根目录运行。

## 教程

[教程](tutorial/README.md)围绕一个图书馆，从运行第一个项目讲到上线：

- [第 1 章 安装并运行图书馆](tutorial/01-run.md)：安装命令行，生成并运行项目。
- [第 2 章 写自己的模块：书评](tutorial/02-module.md)：`module new`，新建迁移，调用别的模块，让 AI 编程助手加功能。
- [图书示例](../cmd/drugox/README.md#创建项目)：五个示例按顺序从基础入门讲到多租户；运行步骤写在生成项目的 `README.md` 里。
- [给已有的模块加消息队列](guides/add-queue.md)：手工加一遍，看清 `--with-queue` 做了哪些事。
- [在不同的项目里加模块](guides/modules-in-projects.md)：各种数据库的项目，两种多租户。

## 组件参考

每个包目录里的 README 讲这个包怎么用。函数和类型的说明看 `go doc` 或 pkg.go.dev。

| 组件 | 管什么 |
| --- | --- |
| [drugox 命令行](../cmd/drugox/README.md) | 生成项目、模块和迁移，只在开发时用 |
| [app](../app/README.md) | 应用内核：注册模块，安排启动和关闭顺序，自带命令（`serve`、`migrate`、`queue`、`job` 等） |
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

## 运维

- [部署和运维](guides/deploy.md)：构建、配置、部署顺序、健康检查、多实例、新租户的库。
- [升级 drugox](guides/upgrade.md)：把项目升级到新版本的 drugox。
- [常见问题](guides/troubleshooting.md)：安装、编译、启动、迁移、多租户、消息队列时的报错。

## 原理

- [架构概览](architecture.md)：各部分怎么配合，模块内怎么分层，租户怎么从请求走到库。
- 各组件有意不做的事：[app](../app/README.md#不做的事)、[mdb](../mdb/README.md#不做的事)、[mcache](../mcache/README.md#不做的事)、[mqueue](../mqueue/README.md#不做的事)、[mjob](../mjob/README.md#不做的事)、[mhttpx](../mhttpx/README.md#不做的事)、[mlang](../mlang/README.md#不做的事)、[mlog](../mlog/README.md#不做的事)、[mredis](../mredis/README.md#不做的事)、[mtenant](../mtenant/README.md#不做的事)。

## 参与开发

- [AGENTS.md](../AGENTS.md)：代码、注释、文档的约定。
- [templates](../templates/README.md)：项目骨架、模块样板和图书示例怎么生成，改了以后怎么检查。
