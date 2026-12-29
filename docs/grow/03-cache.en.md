# 3. More visitors: add a cache

[简体中文](03-cache.md) | English

**What happened**: popular products are looked up again and again, and every time the database is read.

**What to do**: add a cache to the project and let the `product` module read it first. The project was generated without a cache, so add one now:

```bash
drugox cache add memory
```

Caching is a matter of the `data` package alone; the API and the business rules stay as they are.

## Read the cache first

Import `log/slog` and `github.com/qq1060656096/drugox/mcache` in `internal/module/product/data/product.go`. Replace the repository type and constructor with the following code.

```go
type productRepo struct {
	cache mcache.Cache
}

// NewProductRepo creates a product repository with a cache.
func NewProductRepo(cache mcache.Cache) *productRepo {
	return &productRepo{cache: cache}
}
```

Add the field `AfterUpdate func(context.Context, uint64)` to `ProductService` in `service/product.go`. In `internal/module/product/module.go` replace the two lines that construct the use case and service. The repository owns the cache key and implements the callback below.

```go
repo := data.NewProductRepo(a.Cache.MustBin("default"))
uc := biz.NewProductUsecase(repo)
svc = service.NewProductService(uc)
svc.AfterUpdate = repo.Invalidate
```

In `data/product.go`, replace `FindByID` so it only queries the database on a cache miss. If the cache itself fails, log it and read the database.

```go
func (r *productRepo) FindByID(ctx context.Context, id uint64) (*biz.Product, error) {
	rec, err := mcache.Remember(ctx, r.cache, cacheKey(id), 0, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return load(ctx, id) // only when it is not in the cache
	})
	if err != nil && !errors.Is(err, biz.ErrNotFound) && ctx.Err() == nil {
		// a broken cache only makes this slower, the product is still served
		slog.WarnContext(ctx, "product: cache failed, reading the database", "id", id, "error", err)
		rec, err = load(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// load reads a product straight from the database.
func load(ctx context.Context, id uint64) (record, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return record{}, err
	}
	return find(db, id)
}

// cacheKey returns the cache key of a product.
func cacheKey(id uint64) string { return fmt.Sprintf("product:%d", id) }
```

This example caches single-product reads outside transactions. `Remember` can combine concurrent misses, so the loader has its own three-second timeout. If a later feature reads a product inside a transaction, use `load(txCtx, id)` to see uncommitted changes without exposing them through the cache.

The cache is in the process for now, so it cannot be unreachable. Step 5 changes it to Redis, and then this fallback keeps products available when Redis is down.

## Invalidate after a successful write

`UpdateProduct` wraps the write and read in one transaction. Invalidating inside the repository would allow a concurrent reader to cache the old value before commit. Run the callback once the transaction commits. Log failures so the cache entry can be removed later. The default TTL is ten minutes.

Add this helper to `data/product.go`.

```go
// Invalidate removes the cached product after a successful write.
func (r *productRepo) Invalidate(ctx context.Context, id uint64) {
	if err := r.cache.Delete(ctx, cacheKey(id)); err != nil {
		slog.WarnContext(ctx, "product: cache invalidation failed", "id", id, "error", err)
	}
}
```

In `service/product.go`, inside `UpdateProduct`, insert this after the transaction error check and before `out := toProductOutput(p)`.

```go
if s.AfterUpdate != nil {
	s.AfterUpdate(ctx, p.ID)
}
```

`Delete` in `data/product.go` runs one independent statement. Call the method before its final `return nil`.

```go
r.Invalidate(ctx, id)
```

If a caller later groups writes into a transaction, invalidate after `Transaction` returns `nil`. A rollback needs no invalidation.

In `data/product_test.go` and `service/product_test.go`, pass `idbtest.Cache(t)` to `NewProductRepo`. Keep the `data.` prefix in the service test. Then run the tests.

```bash
gofmt -w internal/module/product
go test ./internal/module/...
```

## See it work

Restart the service. Look the product up once, then change the database behind the API's back:

```bash
curl -s localhost:8080/v2/products/1
sqlite3 runtime/app.db "UPDATE products SET name = 'Changed in the database' WHERE id = 1"
curl -s localhost:8080/v2/products/1      # still Keyboard: it comes from the cache
```

A change made through the API takes effect at once:

```bash
curl -s -X PUT -H 'Content-Type: application/json' -d '{"name":"Keyboard Pro","description":"Mechanical, 87 keys"}' localhost:8080/products/1
curl -s localhost:8080/v2/products/1      # Keyboard Pro
```

If you do not have the `sqlite3` command, skip the step that changes the database.

Next: [4. Taking orders: add modules and a message queue](04-queue.en.md)
