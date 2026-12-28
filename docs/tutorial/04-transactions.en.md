# Chapter 4 Lending: transactions and concurrency

[简体中文](04-transactions.md) | English

Every time a reader borrows or returns a book, several tables change together, and two people may try to borrow the last copy at the same time. This chapter uses the `standard` profile to show how to write a transaction, how to prevent lending more copies than exist, and how to change another module's table in the same transaction. Then you open a transaction in your own module.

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

3. Read the code: the borrow transaction. `Borrow` in `internal/module/lending/data/lending.go` does three steps inside `mdb.Default.Transaction(ctx, func(ctx context.Context) error { ... })`:
   1. add 1 to the reader's loan count;
   2. take one copy;
   3. write a loan record.

   When the callback returns an error, the whole transaction rolls back. `Return` works the same way.

4. Read the code: preventing over-lending. Instead of first checking whether a copy is available and then changing it, one conditional `UPDATE` does both:

   ```sql
   UPDATE books SET available = available - 1, updated_at = ? WHERE id = ? AND available > 0
   ```

   If no row is affected, no copy is available. When two requests borrow the last copy at the same time, the database makes sure only one update succeeds; there is no need to lock and then read. The reader's loan limit is written the same way: `WHERE active_loans < limit`.

5. Read the code: changing another module's table in the same transaction. The `books` table belongs to the book module, so lending does not write it directly. It calls the `stock` package (`internal/module/book/stock`), which the book module provides for other modules: `stock.Take` and `stock.Restore` take lending's transaction `tx` and take or restore a copy inside it.

6. In a generated module, pass the callback context to each operation. Every repository calls `mdb.Default.DB(ctx)` to get its current session.

   ```go
   err := mdb.Default.Transaction(ctx, func(txCtx context.Context) error {
       db, err := mdb.Default.DB(txCtx)
       if err != nil {
           return err
       }
       return db.Create(&rec).Error
   })
   ```

   An error or panic rolls back the transaction. The parent context keeps its original handle. Keep slow calls outside the transaction.

## Expand your understanding

- **When you need a cache**: the modules of the project read the database directly. When a query really needs a cache, first add one to the project with `drugox cache add memory` (or `redis`), then keep it inside that module's `data` package: read with `mcache.Remember`, and delete the key after the module's own updates and deletes commit. Do not cache columns that other modules change in their transactions (such as the available copies here); then no other module has to know about the cache. See [mcache: Remember](../../mcache/README.md#remember) (in Chinese); with several instances the cache must be Redis, see [Deployment: multiple instances](../guides/deploy.md#多实例) (in Chinese).
- **Tenant databases** use a separate connection per tenant in Chapter 6. Bind the tenant before invoking `data.Tenancy.Transaction`. See [mdb](../../mdb/README.en.md#default-database-and-context).

## Related concepts

- [Using a single database with mdb](../../mdb/README.en.md#single-database) explains groups, connections, and connection pools.

Previous: [Chapter 3 Bulk import: message queues](03-queue.en.md) · Next: [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md)
