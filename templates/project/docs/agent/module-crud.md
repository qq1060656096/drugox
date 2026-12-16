# 在已有模块里加一个资源

适用于：模块里要再管一张表，如订单模块加订单行 `order_item`，有自己的增删改查。和主资源关系不大、需要单独注册的，用 `go tool drugox module new` 新建一个模块更简单，先问用户。先读 [module-reference.md](module-reference.md) 的公共步骤，下面只写这项功能特有的部分。

## 生成参照

这里参照直接用新资源的名字，不加 `_ref`：

```bash
go tool drugox module new order_item --no-register [租户参数]
```

租户参数**必须和目标模块的 `data.Tenancy` 一致**：一个模块的表都在同一种库里，迁移放在同一个分组。要加消息、任务时再加 `--with-queue`、`--with-job`，并照 [module-queue.md](module-queue.md)、[module-job.md](module-job.md) 处理。

## 移过来的部分

| 参照里 | 放到目标模块 |
| --- | --- |
| `biz/order_item.go` 和测试 | `biz/order_item.go`；`ErrNotFound` 这类模块共用的错误用目标已有的，删掉重复的 |
| `biz/biztest/repo.go` 的内存实现 | `biz/biztest/order_item.go`，类型改名（`Repo` → `OrderItemRepo`，`NewRepo` → `NewOrderItemRepo`），`ErrStorage` 用目标已有的 |
| `data/order_item.go` 和测试 | `data/order_item.go`；`data.go`（`Data`、`NewData`、`Tenancy`、`DB`、`now`）用目标已有的，参照的不要 |
| `service/order_item.go` 和测试 | `service/order_item.go` |
| `entry/http.go`、`entry/cmd.go` 和测试 | 只移用户要的入口：`entry/order_item_http.go`、`entry/order_item_cmd.go`；目标已有的 `parseID`、`queryInt`、`httpError`、`cmdError`、`printJSON` 复用 |
| `module.go` 的 `Boot` 里 `NewOrderItemRepo`、`NewOrderItemUsecase`、`NewOrderItemService` | 目标 `Boot` 里，用目标已有的那个 `Data`（`data.NewOrderItemRepo(d)`） |
| `module.go` 的 `Routes`、`Commands` | 在目标已有的 `Routes` 里加一行；命令作为目标模块命令的子命令（`order item create`），或者问用户要不要单独的命令 |
| 参照的迁移 `migrations/<分组>/<序号>_<日期>_create_order_items.order_item.<数据库>.sql` | 改名为 `...create_order_items.order.<数据库>.sql`：文件名里的模块段换成目标模块名，序号和日期不动 |

- 同一个包里会重名的名字加上资源名，如 `itemRecord`、`OrderItemHTTP`；和主资源相同的常量（`cacheTTL`、`findTimeout`、`defaultPage`、`defaultSize` 等）直接用目标已有的。常见的有 `record`、`rows`、`toBiz`、`toRecord`、`find`、`forget`、`cacheKey`、`fieldErrors`，`entry` 里的 `HTTP`、`NewHTTP`、`Command` 和各个处理函数，以及测试里的 `recordRepo`、`newService`、`seed`、`newTestRouter` 和测试函数名；以 `go build`、`go vet` 报的重复定义为准。
- 参照里写着 `order_item` 的错误信息前缀、日志通道改成模块名加资源，如 `order: create item: ...`；缓存 key 要带上资源名，和主资源的 key 区分开（参照的 `cacheKey`）。
- 迁移文件在清理之前改名，清理时 `rm migrations/*/*.order_item.*.sql` 就不会删掉它；如果已经有执行过的同名迁移，停下来问用户。
- 资源之间的关联（如订单行属于订单）写在 biz 的规则里，不要在 data 里跨仓储调用：要在新建订单行时检查订单存在，就让 `NewOrderItemUsecase` 也收 `OrderRepo`，在 `Boot` 里把同一个订单仓储传进去；订单不存在时返回单独的错误（如 `biz.ErrOrderNotFound`），入口转成 400，不要用 `ErrNotFound`，否则会被当成订单行不存在返回 404。要不要检查、删除订单时订单行怎么办，问用户。

## 按业务写的部分

- 表的字段、索引、约束：问清楚用户，改迁移、`data` 的 `record`、`biz` 的实体、`service` 的请求和返回。迁移只改项目所用数据库那一份。
- 要哪些接口、哪些子命令。

## 清理

这里参照就是新资源，清理是删掉 `internal/module/order_item`（代码已经移走、迁移已经改名之后）。公共步骤里的 grep 这次一定有输出（目标模块里的新代码就叫 `OrderItem`），改成确认目录已经删掉、`cmd/app/main.go` 里没有 `order_item`，`ls migrations/*/*.order_item.*.sql` 没有文件。

## 检查

`make init` 执行新迁移（这时迁移已经属于目标模块；想先看会执行哪些迁移，用 `go run -tags drugox_app_all_commands ./cmd/app migrate up --dry-run`）；`make check`；再用接口或命令新建、查询一条。
