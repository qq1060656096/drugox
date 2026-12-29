# 3. 逛的人多了：加缓存

简体中文 | [English](03-cache.en.md)

**遇到了什么**：热门的商品反复被查，每次都读数据库。

**怎么做**：给项目加上缓存，让 `product` 模块查商品时先读缓存。项目生成时没有缓存，现在加上：

```bash
drugox cache add memory
```

缓存只是 `data` 包的事，接口和业务规则都不用改。

## 读的时候先读缓存

在 `internal/module/product/data/product.go` 中导入 `log/slog` 和 `github.com/qq1060656096/drugox/mcache`，替换仓储类型和构造函数。

```go
type productRepo struct {
	cache mcache.Cache
}

// NewProductRepo 创建使用缓存的商品仓储。
func NewProductRepo(cache mcache.Cache) *productRepo {
	return &productRepo{cache: cache}
}
```

在 `service/product.go` 的 `ProductService` 里加字段 `AfterUpdate func(context.Context, uint64)`。在 `internal/module/product/module.go` 中把创建用例和服务的两行换成下面的代码。服务只通知更新成功，缓存 key 和清理方法都在仓储里。

```go
repo := data.NewProductRepo(a.Cache.MustBin("default"))
uc := biz.NewProductUsecase(repo)
svc = service.NewProductService(uc)
svc.AfterUpdate = repo.Invalidate
```

回到 `data/product.go`，把 `FindByID` 换成先读缓存、没有时才查库。缓存出错时记日志，直接查库。

```go
func (r *productRepo) FindByID(ctx context.Context, id uint64) (*biz.Product, error) {
	rec, err := mcache.Remember(ctx, r.cache, cacheKey(id), 0, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return load(ctx, id) // 缓存里没有时才查库
	})
	if err != nil && !errors.Is(err, biz.ErrNotFound) && ctx.Err() == nil {
		// 缓存坏了只是慢一点，商品照样能看
		slog.WarnContext(ctx, "product: cache failed, reading the database", "id", id, "error", err)
		rec, err = load(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// load 直接从库里读商品 id。
func load(ctx context.Context, id uint64) (record, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return record{}, err
	}
	return find(db, id)
}

// cacheKey 返回商品 id 的缓存 key。
func cacheKey(id uint64) string { return fmt.Sprintf("product:%d", id) }
```

本例只缓存事务外的商品详情。`Remember` 会合并并发的缓存未命中，所以查询函数单独设置了 3 秒超时。以后如果要在事务里读刚改过的商品，用 `load(txCtx, id)` 直接读库，避免读到旧缓存或把未提交的内容写进缓存。

现在的缓存在进程里，不会连不上；第 5 步换成 Redis 后，断开时就靠这一段。

## 写库成功后清除缓存

`UpdateProduct` 在同一个事务里更新并读回。仓储返回时事务还没提交，这时清缓存，并发请求可能又把旧值读进缓存。等事务提交成功再调用回调，清除失败时记日志，便于补删。默认缓存有效期为 10 分钟。

在 `data/product.go` 里加上这个方法。

```go
// Invalidate 在写入提交成功后清除商品缓存。
func (r *productRepo) Invalidate(ctx context.Context, id uint64) {
	if err := r.cache.Delete(ctx, cacheKey(id)); err != nil {
		slog.WarnContext(ctx, "product: cache invalidation failed", "id", id, "error", err)
	}
}
```

在 `service/product.go` 的 `UpdateProduct` 里，检查完事务错误之后、`out := toProductOutput(p)` 之前加上回调。

```go
if s.AfterUpdate != nil {
	s.AfterUpdate(ctx, p.ID)
}
```

`data/product.go` 的 `Delete` 是独立的单条写入，在最后的 `return nil` 前加一行。

```go
r.Invalidate(ctx, id)
```

以后把多次写入合并到同一个事务时，把清除缓存移到 `Transaction` 成功返回之后。回滚时无需清除。

在 `data/product_test.go` 和 `service/product_test.go` 给 `NewProductRepo` 传参 `idbtest.Cache(t)`，服务测试里保留 `data.` 前缀，然后跑测试。

```bash
gofmt -w internal/module/product
go test ./internal/module/...
```

## 看看效果

重启服务。先查一次，再绕过接口直接改数据库：

```bash
curl -s localhost:8080/v2/products/1
sqlite3 runtime/app.db "UPDATE products SET name = 'Changed in the database' WHERE id = 1"
curl -s localhost:8080/v2/products/1      # 还是 Keyboard：读的是缓存
```

通过接口修改，缓存马上失效：

```bash
curl -s -X PUT -H 'Content-Type: application/json' -d '{"name":"Keyboard Pro","description":"Mechanical, 87 keys"}' localhost:8080/products/1
curl -s localhost:8080/v2/products/1      # Keyboard Pro
```

没有 `sqlite3` 命令时，跳过直接改数据库的那一步。

下一步：[4. 开始接单：加模块和消息队列](04-queue.md)
