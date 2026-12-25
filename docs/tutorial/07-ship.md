# 第 7 章 上线

简体中文 | [English](07-ship.en.md)

把第 1、2 章的图书馆打成镜像，按部署顺序跑一遍：检查配置，执行迁移，启动服务，确认就绪，再优雅关闭。这一章只讲怎么做，每一步背后的规则写在[部署和运维](../guides/deploy.md)里。

## 目标

- 构建镜像。
- 按部署顺序先检查配置、执行迁移，再启动服务。
- 用健康检查确认服务就绪，用 SIGTERM 优雅关闭。

## 前提

- 第 2 章做完的 `library` 项目。
- Docker。

## 步骤

1. 构建镜像：

   ```bash
   make docker-build      # 镜像名是项目名 library
   ```

   镜像里只有程序、`config/` 和 `translations/`，以非 root 用户运行，入口是 `/app/app`，默认命令是 `serve`。运行别的命令时，把子命令写在镜像名后面。

2. 建一个卷，放 SQLite 的库。库在容器的 `/app/runtime` 下，容器删掉后数据还要在：

   ```bash
   docker volume create library-data
   ```

3. 检查配置：

   ```bash
   docker run --rm -e APP_ENV=prod library config check
   ```

   它加载配置、展开环境变量、校验所有段，打印生效的配置，密码打码。它不连数据库，出错时退出码不是 0，可以放进流水线。

4. 执行迁移：

   ```bash
   docker run --rm -e APP_ENV=prod -v library-data:/app/runtime library migrate up
   ```

   迁移只从一个地方执行一次，不要写进每个副本的启动命令。

5. 启动服务，确认就绪：

   ```bash
   docker run -d --name library -e APP_ENV=prod -v library-data:/app/runtime -p 8080:8080 library
   curl localhost:8080/readyz    # {"status":"ok","checks":{"database":"ok"}}
   docker exec library /app/app book add --isbn 9780132350884 --title "Clean Code" --copies 2
   curl localhost:8080/books/1
   ```

   `/healthz` 是存活探针，进程活着就返回 200。`/readyz` 是就绪探针，会 Ping 数据库，不通时返回 503。镜像里没有 shell，所以 `docker exec` 直接运行程序 `/app/app`。

6. 优雅关闭：

   ```bash
   docker stop library                                   # 发 SIGTERM
   docker inspect library --format '{{.State.ExitCode}}'  # 0
   ```

   收到 SIGTERM 后，`serve` 马上不接新连接，等正在处理的请求完成后退出。`docker stop` 默认只等 10 秒就强行结束，比 `http.shutdown_timeout` 的默认值 30 秒短。正式环境里，宽限时间要比它长。

7. 有消息队列的项目，部署时多两步，还多一种进程。迁移之后、启动之前执行：

   ```bash
   docker run --rm -e APP_ENV=prod library queue topic create --all
   docker run --rm -e APP_ENV=prod library queue consumer create --all
   ```

   消费者是单独的进程：`docker run -d ... library queue consumer run --all`。用数据库做队列后端、库又是 SQLite 时，要挂同一个卷。后台任务（如第 5 章的 `notice:relay`）由 crontab 或 K8s CronJob 按时运行 `job run <模块>:<任务>`，跑完就退出。

## 进一步了解

- **部署顺序的规则**：迁移只执行一次，迁移要和正在运行的旧版本兼容，topic 和消费组每次部署都建，以及用 `--dry-run` 先看再做，见[部署和运维：部署顺序](../guides/deploy.md#部署顺序)。
- **K8s 的探针、preStop 和宽限时间**：见[部署和运维：健康检查和关闭](../guides/deploy.md#健康检查和关闭)。
- **开多个实例**：SQLite 只能在一台机器上运行，`memory` 缓存要换成 Redis，消费者数不超过分区数，见[部署和运维：多实例](../guides/deploy.md#多实例)。已有的项目怎么换成 MySQL 和 Redis，见[从小项目到大项目：换成 MySQL 和 Redis](../grow/05-scale.md)。
- **按环境变的配置**：在配置里写 `${VAR}`，部署时用环境变量给，见[部署和运维：配置](../guides/deploy.md#配置)。
- **只带部分自带命令的项目**：镜像里的程序没有 `migrate` 等命令，部署步骤用 `make build-ops` 编译的程序执行，见[部署和运维：构建](../guides/deploy.md#构建)。
- **升级和排错**：升级 drugox 见[升级](../guides/upgrade.md)，常见问题见[排错](../guides/troubleshooting.md)。

## 相关概念

- [app：生命周期](../../app/README.md#生命周期)：`New`、`Boot`、`Run`、`Shutdown`。
- [app：健康检查](../../app/README.md#健康检查)

上一章：[第 6 章 多馆运营：多租户](06-multitenancy.md) · 下一章：[第 8 章 接入老系统：消费已有的 Kafka](08-existing-kafka.md)
