# 第 4 章 借阅：事务和并发

简体中文 | [English](04-transactions.en.md)

读者借书、还书，每次都要同时改好几张表，还可能两个人同时借最后一册。这一章用 profile `standard` 看事务怎么写、怎么防止超借、怎么在同一个事务里改别的模块的表，再写一个跨仓储的回滚测试。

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

3. 从 `internal/module/lending/service/lending.go` 的 `BorrowBook` 跟进一次借书。`service` 调用 `mdb.Default.Transaction`，把回调收到的 `txCtx` 传给 `s.uc.BorrowBook`。`biz` 校验参数后，把同一个上下文交给 `data/lending.go` 的 `Borrow`。仓储用 `db, err := mdb.Default.DB(ctx)` 取得当前事务，完成三步。
   1. 读者的借阅数加 1；
   2. 借出一册；
   3. 写一条借阅记录。

   回调返回错误时，整个事务回滚。还书时，`ReturnBook` 也在 `service` 开启事务。它在事务内调用 `Returned` 钩子，提交成功后才用原来的 `ctx` 调用 `Committed`。

4. 读代码：防止超借。不是先查有没有可借的册数再改，而是用一条带条件的 `UPDATE`：

   ```sql
   UPDATE books SET available = available - 1, updated_at = ? WHERE id = ? AND available > 0
   ```

   更新 0 行有两种可能，书不存在，或者已经借完。`stock.Take` 会再查一次，分别返回 `ErrNotFound` 或 `ErrUnavailable`。只剩一册时，两个请求中只有一个能把库存减到 0。读者的借阅上限也在更新语句里检查。

5. 看事务怎么跨模块。`Borrow` 调用 `internal/module/book/stock` 的 `stock.Take(ctx, bookID)`。库存操作在 `book/data/stock.go` 里通过 `mdb.Default.DB(ctx)` 加入同一个事务。后面写借阅记录失败，库存也会回滚。

6. 动手验证两个仓储能否一起回滚。把下面的测试追加到 `internal/module/lending/service/lending_test.go`。文件里已有所需的导入和辅助函数。`newFixture` 创建临时库，测试不会改动前面登记的馆藏。

   ```go
   // TestRollbackAcrossRepositories 检查图书和读者记录是否一起回滚。
   func TestRollbackAcrossRepositories(t *testing.T) {
       f := newFixture(t, Options{})
       ctx := mdb.Default.WithDB(t.Context(), f.db)
       stop := errors.New("cancel registration")
       var bookID, readerID uint64

       err := mdb.Default.Transaction(ctx, func(txCtx context.Context) error {
           bookID = f.book(t, txCtx, "9780132350884", 1)
           readerID = f.reader(t, txCtx)
           require.Equal(t, 1, f.available(t, txCtx, bookID))
           return stop
       })
       require.ErrorIs(t, err, stop)

       _, err = f.books.FindByID(ctx, bookID)
       require.ErrorIs(t, err, bookbiz.ErrNotFound)
       _, err = f.repo.FindReaderByID(ctx, readerID)
       require.ErrorIs(t, err, biz.ErrReaderNotFound)
   }
   ```

   ```bash
   gofmt -w internal/module/lending/service/lending_test.go
   go test -count=1 -v ./internal/module/lending/service -run 'Test(RollbackAcrossRepositories|BorrowLastCopy|ReturnRollsBack)$'
   ```

   三个测试都应该通过。回调内把 `txCtx` 传给两个仓储，它们各自调用 `mdb.Default.DB(txCtx)`，就能使用同一个事务。返回 `stop` 后，改用外层 `ctx` 查询，两条记录都应该查不到。应用入口已经绑定默认库，这里手动调用 `WithDB` 是因为测试直接调用仓储。

## 进一步了解

- **要加缓存时**：项目里的模块都直接读库。某个查询确实要缓存时，先用 `drugox cache add memory`（或 `redis`）给项目加上缓存，再只在这个模块的 `data` 包里做：读的时候用 `mcache.Remember`，自己的修改、删除提交之后删掉对应的 key。别的模块会在它们的事务里改的列（如这里的可借册数）不要放进缓存，这样别的模块不用知道有缓存。用法见 [mcache：Remember](../../mcache/README.md#remember)；开多个实例时缓存要用 Redis，见[部署和运维：多实例](../guides/deploy.md#多实例)。
- **按租户选库**时，第 6 章的项目在入口绑定租户专用连接。`service` 用 `s.tenancy.Transaction` 开启事务，仓储用 `Tenancy.DB(ctx)` 取库。见 [mdb](../../mdb/README.md#默认库和上下文)。

## 相关概念

- [mdb：单库](../../mdb/README.md#单库)：分组、连接和连接池。

上一章：[第 3 章 批量导入：消息队列](03-queue.md) · 下一章：[第 5 章 可借提醒：发件箱和后台任务](05-outbox.md)
