# 给已有模块加后台任务

适用于：要一个按需或定时执行的批处理，如清理过期数据、对账、补发。任务用 `go run ./cmd/app job run <模块>:<任务名>` 执行一次，定时执行交给 crontab 或 K8s CronJob，应用里没有调度器。先读 [module-reference.md](module-reference.md) 的公共步骤，下面只写这项功能特有的部分。

## 生成参照

```bash
go tool drugox module new order_ref --no-register --with-job [租户参数]
```

参照的任务是 `purge_inactive`：分批删除停用超过 30 天的记录。它只是演示任务怎么接到各层，**不要照抄它的业务**：它依赖 `status` 列和"停用"这个状态，目标实体不一定有。

## 移过来的部分

任务从上到下经过每一层，参照里每层都有一段（搜 `PurgeInactive`）：

| 层 | 参照里 | 放到目标模块 |
| --- | --- | --- |
| 模块 | `module.go` 的 `Jobs`（和 `mjob` 的导入） | `module.go` 的 `app.Module`；已经有 `Jobs` 时在返回的列表里加一项 |
| service | `PurgeInactiveOrderRefsRequest`、`PurgeInactiveOrderRefsReply`、`PurgeInactiveOrderRefs` | `service` 包里实体的文件，改成任务的动词（如 `CloseExpiredOrders`） |
| biz | `InactiveRetention`、`PurgeBatch` 这类规则常量，`OrderRefRepo.PurgeInactive`，`OrderRefUsecase.PurgeInactiveOrderRefs` | `biz` 包里实体的文件：规则（期限、每批条数）在 biz，存取接口加一个方法 |
| data | `orderRefRepo.PurgeInactive` | `data` 包里实体的仓储 |
| biztest | `Repo.PurgeInactive` | `biz/biztest` 的内存实现也实现这个方法，否则编译不过 |
| 测试 | 各层 `*_test.go` 里 `PurgeInactive` 的用例 | 对应的测试文件 |

- 任务的名字是英文小写加下划线，完整名字是 `<模块>:<任务名>`；`Description` 写英文，执行后用模块的日志通道记一条结果。
- 任务的 `Run` 在应用 `Boot` 之后执行，直接调用 service，和 HTTP、命令行一样不碰 biz、data。
- 任务的 ctx 里没有租户，data 层用 `r.data.db.Each` 处理所有业务库：多库多租户时对每个租户的库调用一次（传入的 ctx 带着这个租户），其他时候只调用一次共享业务库。单库多租户的任务处理所有租户的行，所以查询不按 `tenant_id` 过滤；删缓存时要像参照那样用 `mtenant.WithID` 带上那条记录的租户。
- 大量数据分批处理，每批一个短事务，不要一个事务处理全部；批之间重新查询，条件里再带上一次筛选条件，避免误处理中途变了的记录。
- 改了数据后删掉对应记录的缓存（参照里的 `forget`）。
- 任务可能中途失败后重跑，写成重复执行也没有问题的样子。

## 按业务写的部分

- 任务做什么、筛选条件、期限、每批多少条，问清楚用户；需要新列或索引时用 `go tool drugox migrate new` 加迁移。
- 多久执行一次由部署决定，在回复里告诉用户怎样配置 crontab 或 CronJob。

## 检查

`make check`；`go run ./cmd/app job list` 能看到任务；再 `go run ./cmd/app job run order:<任务名>` 执行一次。
