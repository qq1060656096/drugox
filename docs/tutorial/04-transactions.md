# 第 4 章 借阅：事务和并发

简体中文 | [English](04-transactions.en.md)

读者借书、还书，每次都要同时改好几张表，还可能两个人同时借最后一册。这一章用 profile `standard` 看事务怎么写、怎么防止超借、怎么在同一个事务里改别的模块的表，再在自己的模块里开事务。

## 目标

- 在一个事务里改几张表，任何一步失败时一起回滚。
- 两个请求同时借最后一册时，只有一个成功。
- 在自己的事务里改别的模块的表，但不直接写它的表。

## 前提

- 第 1 章装好的 drugox。
- 不需要消息队列和缓存。

## 步骤

1. 生成项目并初始化：

   ```bash
   drugox new library-standard --profile standard --mod-path example.com/library
   cd library-standard
   make init
   ```

2. 照生成项目 `README.md` 里“示例”一节的步骤跑一遍：
   - 准备一本只有一册的书和两位读者，让两人同时借，一个返回 201，一个返回 409；
   - 还书，重复还书返回 409；
   - 把 `lending.fail_return` 改成 `true` 演练还书失败：库存、借阅记录和读者的借阅数一起回滚。

3. 读代码：借书的事务。`internal/module/lending/data/lending.go` 的 `Borrow` 在 `r.data.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {...})` 里做三步：
   1. 读者的借阅数加 1；
   2. 借出一册；
   3. 写一条借阅记录。

   回调返回错误时，整个事务回滚。`Return` 也一样。

4. 读代码：防止超借。不是先查有没有可借的册数再改，而是用一条带条件的 `UPDATE`：

   ```sql
   UPDATE books SET available = available - 1, updated_at = ? WHERE id = ? AND available > 0
   ```

   影响的行数是 0，说明没有可借的册数。两个请求同时借最后一册时，由数据库保证只有一个改成功，不需要先加锁再读。读者的借阅上限也是同样的写法：`WHERE active_loans < 上限`。

5. 读代码：在同一个事务里改别的模块的表。`books` 表归 book 模块管，lending 不直接写它，而是调用 book 模块提供给别的模块用的 `stock` 包（`internal/module/book/stock`）：`stock.Take`、`stock.Restore` 接收 lending 的事务 `tx`，在这个事务里借出、还回一册。

6. 在自己的模块里用事务。`module new` 生成的模块，`data` 包的 `Data` 里是应用的默认库（`*gorm.DB`），仓储里直接用 gorm 的 `Transaction`：

   ```go
   err := r.data.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
   	// 只用 tx 读写；返回错误或 panic 时整个事务回滚
   	return nil
   })
   ```

   回调里只用 `tx` 读写：用 `r.data.db` 的读写不在这个事务里。不要把 `tx` 带出回调；调用别的服务这样的慢操作放在回调外面，回调期间占着一个数据库连接。

## 进一步了解

- **要加缓存时**：项目里的模块都直接读库。某个查询确实要缓存时，先用 `go tool drugox cache add memory`（或 `redis`）给项目加上缓存，再只在这个模块的 `data` 包里做：读的时候用 `mcache.Remember`，自己的修改、删除提交之后删掉对应的 key。别的模块会在它们的事务里改的列（如这里的可借册数）不要放进缓存，这样别的模块不用知道有缓存。用法见 [mcache：Remember](../../mcache/README.md#remember)；开多个实例时缓存要用 Redis，见[部署和运维：多实例](../guides/deploy.md#多实例)。
- **按租户切库时的事务**：第 6 章的项目里，分租户的模块不直接拿连接池，读写和事务都写在 `Use`、`Transaction` 的回调里；回调里为什么只能用 `tx`、不能嵌套，见 [mdb：回调里的规矩](../../mdb/README.md#回调里的规矩)、[mdb：不要嵌套 Use](../../mdb/README.md#不要嵌套-use)。

## 相关概念

- [mdb：单库](../../mdb/README.md#单库)：分组、连接和连接池。

上一章：[第 3 章 批量导入：消息队列](03-queue.md) · 下一章：[第 5 章 可借提醒：发件箱和后台任务](05-outbox.md)
