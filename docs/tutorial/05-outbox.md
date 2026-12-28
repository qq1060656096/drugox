# 第 5 章 可借提醒：发件箱和后台任务

简体中文 | [English](05-outbox.en.md)

所有副本都借出后，读者可以订阅可借提醒。有人还书时，系统把还书记录和待发送的事件一起写入数据库。本章用 `standard-queue` 演示发送失败如何补发、重复投递如何去重，再给自己的模块加一个后台任务。

## 目标

- 在同一个事务里保存还书记录和发件箱事件，提交后再发消息。
- 重复投递同一个事件时，每位读者只留一条通知记录。
- 用后台任务补发没发出去的事件，知道任务怎么定时执行。

## 前提

- 第 3 章（消息队列）和第 4 章（事务）。
- 这个 profile 会补上 `--queue database`。

## 步骤

1. 生成项目并初始化：

   ```bash
   drugox new library-standard-queue --profile standard-queue --mod-path example.com/library
   cd library-standard-queue
   make init
   ```

2. 照生成项目 `README.md` 里“示例”一节的步骤跑一遍：
   - 一个终端运行 `make run`，另一个运行 `make consumer`；
   - 一位读者借走唯一的一册，两位读者订阅这本书，还书后两人各收到一条提醒；
   - 再做三项故障演练：部分读者发送失败后补发，重放死信，从发件箱补发。

3. 读代码：为什么要用发件箱。第 3 章的 `order` 在记录保存之后才发事件，保存成功、发送失败时，记录在库里，事件却丢了。`standard-queue` 把事件和还书写在同一个事务里：
   - `lending/service/lending.go` 的 `ReturnBook` 用 `mdb.Default.Transaction` 开启事务，把回调的 `txCtx` 传给借阅用例和 `Hook.Returned` 钩子。
   - notice 模块的仓储通过 `mdb.Default.DB(ctx)` 拿到同一个事务，把还书事件写进发件箱表 `notice_outbox`（`noticeRepo.AddOutbox`），和还书一起提交或回滚。

4. 读代码：提交后发送，发不出去就补发。事务提交后，钩子的 `Committed` 马上把事件发到 topic `notice.available`。发送失败不影响还书，事件留在发件箱里，由任务 `notice:relay` 补发。把配置 `notice.publish_after_commit` 改成 `false`，就只写发件箱、全部由任务发送：

   ```bash
   go run ./cmd/app notice outbox                # 还没发出去的事件
   go run ./cmd/app job run notice:relay         # 发出去，跑完就退出
   ```

   任务写在 `module.go` 的 `Jobs` 里。上线时用 crontab 或 K8s CronJob 定时执行它。

5. 读代码：两个模块怎么接上。lending 不依赖 notice。`cmd/app/main.go` 里注册的是 `lending.Module(notice.ReturnHook)`，lending 在 `Boot` 里用这个函数创建钩子。lending 的表只有 lending 自己读写，notice 只在钩子拿到的事务里写自己的表。

6. 读代码：按读者去重。消费组 `notice.notifier` 处理事件时调用 `biz` 的 `NotifySubscribers`：
   - `NoticeService.saveNotification` 为每位读者单独开启事务。仓储的 `SaveNotification` 用 `mdb.Default.DB(ctx)` 取得这个事务，写入通知并把订阅标为已通知。唯一键 `(event_id, reader_id)` 保证同一事件给每位读者只记一条通知。以后接入短信服务时，还要给外部发送接口传幂等键。
   - 只管还书时就在等的订阅。还书时把在等这本书的订阅里最大的 ID 记进事件（`last_subscription_id`），处理时不碰 ID 比它大的：事件可能很久以后才处理（重试、重放死信），这期间新来的订阅等的是下一次还书，被旧事件结束掉的话，下一次还书时就收不到提醒了。
   - 有读者发送失败时返回错误，整条消息重试，或者进死信。重试、重放时只剩还没通知到的读者。

   运行发件箱、部分失败和重放测试。发送成功后，如果进程还没写入 `sent_at` 就退出，补发任务可能再次发布同一事件。

   ```bash
   go test -count=1 -v ./internal/module/notice/service -run 'Test(Outbox|PartialFailure|ReplayOldEvent)$'
   ```

7. 给自己的模块加一个后台任务：

   ```bash
   drugox module new order --with-job
   make init
   go run ./cmd/app job list                       # order:purge_inactive
   go run ./cmd/app job run order:purge_inactive   # 执行一次，跑完就退出
   ```

   任务注册在 `module.go` 的 `Jobs` 里，名字是 `<模块>:<任务>`。生成的任务每批 500 条，删除停用超过 30 天的记录。任务失败时，`job run` 的退出码不是 0，定时任务那边可以报警。

## 进一步了解

- **mqueue 不做事务内发送**：写库和发送之间不丢，由业务用本地的发件箱表解决，原因见 [mqueue：不做的事](../../mqueue/README.md#不做的事)。
- **任务怎么写、怎么定时执行**：任务名、日志、crontab 和 K8s CronJob 的写法，见 [mjob](../../mjob/README.md)、[app：模块任务](../../app/README.md#模块任务)、[app：job list 和 job run](../../app/README.md#job-list-和-job-run)。
- **部署时的任务进程**：定时任务每次启动一个进程，跑完就退出，见[部署和运维：进程](../guides/deploy.md#进程)。
- **一位读者只有一条在等的订阅**：重复订阅返回原来的那条。这不靠“先查有没有、再插入”，两个同时到的请求都会查到没有；靠的是唯一索引 `uk_subscriptions_waiting`（`reader_id`、`book_id`、`closed_id`）：在等的订阅 `closed_id` 是 0，通知后改成自己的 ID，所以在等的最多一条，结束的不限。见 `data` 的 `SaveSubscription`。
- **发件箱里的事件**：`go run ./cmd/app notice outbox --all` 也列出已经发出去的事件，`sent_at` 是发出的时间。

## 相关概念

- [mqueue：失败处理](../../mqueue/README.md#失败处理)：原地重试和死信。
- [mjob](../../mjob/README.md)：跑完就结束的任务，由系统定时任务调度。

上一章：[第 4 章 借阅：事务和并发](04-transactions.md) · 下一章：[第 6 章 多馆运营：多租户](06-multitenancy.md)
