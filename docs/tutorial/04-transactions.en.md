# Chapter 4 Lending: transactions and concurrency

[简体中文](04-transactions.md) | English

Every time a reader borrows or returns a book, several tables change together, and two people may try to borrow the last copy at the same time. This chapter uses the `standard` profile to show how to write a transaction, how to prevent lending more copies than exist, and how to change another module's table in the same transaction. Then you write a rollback test across two repositories.

## Goal

- Change several tables in one transaction, and roll them all back when any step fails.
- When two requests borrow the last copy at the same time, only one succeeds.
- Change another module's table in your own transaction without writing its table directly.

## Prerequisites

- drugox, installed in chapter 1.
- No message queue or cache needed.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-standard --profile standard --mod-path example.com/library
   cd library-standard
   make init
   ```

2. Follow the steps in the "Example" section of the generated project's `README.en.md`:
   - set up a book with one copy and two readers, and let both borrow it at the same time: one gets 201, the other 409;
   - return the book; returning it again gets 409;
   - set `lending.fail_return` to `true` to rehearse a failed return: stock, the loan and the reader's loan count are all rolled back.

3. Start with `BorrowBook` in `internal/module/lending/service/lending.go`. The service calls `mdb.Default.Transaction` and passes the callback’s `txCtx` to `s.uc.BorrowBook`. After validating the input, `biz` passes the same context to `Borrow` in `data/lending.go`. The repository calls `db, err := mdb.Default.DB(ctx)` to join the transaction and performs three steps.
   1. add 1 to the reader's loan count;
   2. take one copy;
   3. write a loan record.

   An error from the callback rolls back all three steps. For returns, `ReturnBook` starts the transaction in `service`, calls `Returned` inside it and calls `Committed` with the original `ctx` only after a successful commit.

4. Read the code: preventing over-lending. Instead of first checking whether a copy is available and then changing it, one conditional `UPDATE` does both:

   ```sql
   UPDATE books SET available = available - 1, updated_at = ? WHERE id = ? AND available > 0
   ```

   Updating zero rows can mean the book is missing or all its copies are on loan. `stock.Take` checks which happened and returns `ErrNotFound` or `ErrUnavailable`. For an existing book with one copy left, only one of two competing updates can decrement the stock. Lending also checks the reader’s limit in the update.

5. Follow the transaction across modules. `Borrow` calls `stock.Take(ctx, bookID)` in `internal/module/book/stock`. The stock operation in `book/data/stock.go` calls `mdb.Default.DB(ctx)` to join the same transaction. If lending fails to save the loan, the stock change rolls back too.

6. Try a rollback across two repositories. Append this test to `internal/module/lending/service/lending_test.go`. It uses the file’s existing imports and helpers. `newFixture` creates a temporary database, so the test leaves your library data intact.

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

   All three tests should pass. Inside the callback, pass `txCtx` to both repositories. Each calls `mdb.Default.DB(txCtx)` and joins the same transaction. Returning `stop` rolls back both records. Query with the original `ctx` after the callback. The application binds the default database at entry points, so only the standalone test needs `WithDB` here.

## Expand your understanding

- **When you need a cache**: the modules of the project read the database directly. When a query really needs a cache, first add one to the project with `drugox cache add memory` (or `redis`), then keep it inside that module's `data` package: read with `mcache.Remember`, and delete the key after the module's own updates and deletes commit. Do not cache columns that other modules change in their transactions (such as the available copies here); then no other module has to know about the cache. See [mcache: Remember](../../mcache/README.md#remember) (in Chinese); with several instances the cache must be Redis, see [Deployment: multiple instances](../guides/deploy.md#多实例) (in Chinese).
- **Tenant databases** use a separate connection per tenant in Chapter 6. The entry point binds the connection. The service calls `s.tenancy.Transaction` and the repository calls `Tenancy.DB(ctx)`. See [mdb](../../mdb/README.en.md#default-database-and-context).

## Related concepts

- [Using a single database with mdb](../../mdb/README.en.md#single-database) explains groups, connections, and connection pools.

Previous: [Chapter 3 Bulk import: message queues](03-queue.en.md) · Next: [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md)
