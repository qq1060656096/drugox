# 第 4 章 借阅：事务、并发和缓存

简体中文 | [English](04-transactions.en.md)

读者借书、还书，每次都要同时改好几张表，还可能两个人同时借最后一册。这一章用profile `standard` 看事务怎么写、怎么防止超借、事务提交后怎么处理缓存，再在自己的模块里开事务。

## 目标

- 在一个事务里改几张表，任何一步失败时一起回滚。
- 两个请求同时借最后一册时，只有一个成功。
- 事务提交之后再删缓存，查到的是提交后的数据。

## 前提

- 第 1 章装好的 drugox。
- 不需要消息队列。这个 profile 会补上 `--cache memory`：缓存放在进程内存里。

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

3. 读代码：借书的事务。`internal/module/lending/data/lending.go` 的 `Borrow` 在 `r.data.db.Transaction(ctx, func(tx *gorm.DB) error {...})` 里做三步：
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

6. 读代码：缓存。图书详情缓存在缓存 bin `default` 里，key 是 `book:<ID>`。lending 在事务提交之后才删缓存（`r.forget` 调用 `stock.Forget`）。要是在事务里删，提交之前别的请求可能又把旧值读回缓存。删缓存失败只记日志，不让已经提交的借书报错。

7. 在自己的模块里用事务。`idb.DB` 有 `Transaction` 方法，把它加进模块 `data` 包的 `DB` 接口：

   ```go
   type DB interface {
   	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
   	Each(ctx context.Context, fn func(ctx context.Context) error) error
   	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
   }
   ```

   然后在仓储里使用：

   ```go
   err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
   	// 只用 tx 读写；返回错误时整个事务回滚
   	return nil
   })
   ```

   回调里只用 `tx`，不要把 `tx` 带出回调，不要在回调里再调用 `Use` 或 `Transaction`，也不要做慢操作。

## 进一步了解

- **生成的模块已经在用缓存**：读详情用 `mcache.Remember` 先读缓存，修改、删除之后删缓存。项目用 `--cache none` 生成时缓存什么都不存，换成 `memory` 或 `redis` 就生效了，代码不用改。
- **多个实例要用 Redis**：`memory` 缓存只在一个进程里。开多个实例时，一个实例删了缓存，别的实例还留着旧值，所以要用 `--cache redis`，见[部署和运维：多实例](../guides/deploy.md#多实例)。
- **防击穿**：很多请求同时读一个没缓存的 key 时，`Remember` 只让一个去查库，见 [mcache：Remember](../../mcache/README.md#remember)、[mcache：防击穿](../../mcache/README.md#防击穿)。
- **回调里的规矩**：为什么不能嵌套、不能带出 `tx`，见 [mdb：回调里的规矩](../../mdb/README.md#回调里的规矩)、[mdb：不要嵌套 Use](../../mdb/README.md#不要嵌套-use)。

## 相关概念

- [mdb：单库](../../mdb/README.md#单库)：分组、连接和连接池。
- [mcache：读写](../../mcache/README.md#读写)：bin、key 和过期时间。

上一章：[第 3 章 批量导入：消息队列](03-queue.md) · 下一章：[第 5 章 可借提醒：发件箱和后台任务](05-outbox.md)
