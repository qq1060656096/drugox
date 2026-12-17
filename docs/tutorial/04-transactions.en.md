# Chapter 4 Lending: transactions, concurrency and caching

[简体中文](04-transactions.md) | English

Every time a reader borrows or returns a book, several tables change together, and two people may try to borrow the last copy at the same time. This chapter uses the `standard` example to show how to write a transaction, how to prevent lending more copies than exist, and how to handle the cache after a transaction commits. Then you open a transaction in your own module.

## Goal

- Change several tables in one transaction, and roll them all back when any step fails.
- When two requests borrow the last copy at the same time, only one succeeds.
- Delete the cache after the transaction commits, so reads see the committed data.

## Prerequisites

- drugox, installed in chapter 1.
- No message queue needed. The example adds `--cache memory`: the cache lives in process memory.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-standard --example standard --mod-path example.com/library
   cd library-standard
   make init
   ```

2. Follow the steps in the "Example: standard" section of the generated project's `README.en.md`:
   - set up a book with one copy and two readers, and let both borrow it at the same time: one gets 201, the other 409;
   - return the book; returning it again gets 409;
   - set `lending.fail_return` to `true` to rehearse a failed return: stock, the loan and the reader's loan count are all rolled back.

3. Read the code: the borrow transaction. `Borrow` in `internal/module/lending/data/lending.go` does three steps inside `r.data.db.Transaction(ctx, func(tx *gorm.DB) error {...})`:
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

6. Read the code: caching. Book details are cached in the cache bin `default` under the key `book:<ID>`. Lending deletes the cache only after the transaction commits (`r.forget` calls `stock.Forget`). If it deleted inside the transaction, another request could read the old value back into the cache before the commit. A failed cache delete is only logged; it does not turn a committed loan into an error.

7. Use a transaction in your own module. `bizdb.DB` has a `Transaction` method. Add it to the `DB` interface in the module's `data` package:

   ```go
   type DB interface {
   	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
   	Each(ctx context.Context, fn func(ctx context.Context) error) error
   	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
   }
   ```

   Then use it in the repository:

   ```go
   err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
   	// read and write through tx only; returning an error rolls back the whole transaction
   	return nil
   })
   ```

   Inside the callback use only `tx`, do not take `tx` out of the callback, do not call `Use` or `Transaction` again, and do not do slow work.

## Expand your understanding

- **Generated modules already use the cache**: reading details goes through the cache with `mcache.Remember`, and updates and deletes delete the cache. In a project generated with `--cache none` the cache stores nothing; switch to `memory` or `redis` and it takes effect without code changes.
- **Several instances need Redis**: the `memory` cache lives in one process. With several instances, when one instance deletes a cache entry, the others still hold the old value, so use `--cache redis`, see [Deployment: multiple instances](../guides/deploy.md#多实例) (in Chinese).
- **Stampede protection**: when many requests read the same uncached key at once, `Remember` lets only one of them query the database, see [mcache: Remember](../../mcache/README.md#remember) and [mcache: stampede protection](../../mcache/README.md#防击穿) (in Chinese).
- **Rules inside the callback**: why you must not nest calls or take `tx` out, see [mdb: rules inside the callback](../../mdb/README.md#回调里的规矩) and [mdb: do not nest Use](../../mdb/README.md#不要嵌套-use) (in Chinese).

## Related concepts

- [mdb: single database](../../mdb/README.md#单库) (in Chinese): groups, connections and connection pools.
- [mcache: reading and writing](../../mcache/README.md#读写) (in Chinese): bins, keys and expiry.

Previous: [Chapter 3 Bulk import: message queues](03-queue.en.md) · Next: [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md)
