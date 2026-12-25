# 3. More visitors: add a cache

[简体中文](03-cache.md) | English

**What happened**: popular products are looked up again and again, and every time the database is read.

**What to do**: add a cache to the project and let the `product` module read it first. The project was generated without a cache, so add one now:

```bash
drugox cache add memory
```

Caching is a matter of the `data` package alone; the API and the business rules stay as they are.

## Read the cache first

In `internal/module/product/data/data.go`, import `github.com/qq1060656096/drugox/mcache` and give `Data` the cache:

```go
type Data struct {
	db    *gorm.DB
	cache mcache.Cache
}

func NewData(db *gorm.DB, cache mcache.Cache) *Data {
	return &Data{db: db, cache: cache}
}
```

In `internal/module/product/module.go`, replace the line that creates it:

```go
			d := data.NewData(a.DB.MustDefault(), a.Cache.MustBin("default"))
```

Import `mcache` in `internal/module/product/data/product.go` too, and replace `FindByID` so that it reads the cache first and queries the database only when the product is not there:

```go
func (r *productRepo) FindByID(ctx context.Context, id uint64) (*biz.Product, error) {
	rec, err := mcache.Remember(ctx, r.data.cache, cacheKey(id), 0, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return find(r.data.db.WithContext(ctx), id) // only when it is not in the cache
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// cacheKey returns the cache key of a product.
func cacheKey(id uint64) string { return fmt.Sprintf("product:%d", id) }
```

## Delete the entry after a change

In the same file, replace the last line of `Update`, `return rec.toBiz(), nil`, with:

```go
	return rec.toBiz(), r.data.cache.Delete(ctx, cacheKey(p.ID))
```

Replace the last line of `Delete`, `return nil`, with:

```go
	return r.data.cache.Delete(ctx, cacheKey(id))
```

In `internal/module/product/data/product_test.go`, change `NewData(db)` to `NewData(db, idbtest.Cache(t))`, then run the tests:

```bash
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
