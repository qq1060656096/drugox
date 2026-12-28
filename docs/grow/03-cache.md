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
func NewProductRepo(cache mcache.Cache) biz.ProductRepo {
	return &productRepo{cache: cache}
}
```

在 `internal/module/product/module.go` 中，把创建 usecase 的一行改为下面这样。

```go
uc := biz.NewProductUsecase(data.NewProductRepo(a.Cache.MustBin("default")))
```

回到 `data/product.go`，把 `FindByID` 换成先读缓存、没有时才查库。

```go
func (r *productRepo) FindByID(ctx context.Context, id uint64) (*biz.Product, error) {
	rec, err := mcache.Remember(ctx, r.cache, cacheKey(id), 0, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		db, err := mdb.Default.DB(ctx)
		if err != nil {
			return record{}, err
		}
		return find(db, id) // 缓存里没有时才查库
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// cacheKey 返回商品 id 的缓存 key。
func cacheKey(id uint64) string { return fmt.Sprintf("product:%d", id) }
```

本例只缓存事务外的商品详情。`Remember` 会合并并发的缓存未命中，所以查询函数单独设置了 3 秒超时。以后如果要在事务里读刚改过的商品，用 `mdb.Default.DB(txCtx)` 和 `find` 直接读库，避免读到旧缓存或把未提交的内容写进缓存。

## 写库成功后清除缓存

本例的 `Update` 和 `Delete` 没有外层事务。数据库已经提交后，删缓存失败也不能撤销这次写入。记录失败的商品 ID，便于排查和补删。生成配置的缓存有效期是 10 分钟，这段时间内仍可能读到旧值。

在 `data/product.go` 里加上这个方法。

```go
func (r *productRepo) invalidate(ctx context.Context, id uint64) {
	if err := r.cache.Delete(ctx, cacheKey(id)); err != nil {
		slog.WarnContext(ctx, "product: cache invalidation failed", "id", id, "error", err)
	}
}
```

在 `Update` 最后的 `return rec.toBiz(), nil` 前加一行。

```go
r.invalidate(ctx, p.ID)
```

在 `Delete` 最后的 `return nil` 前加一行。

```go
r.invalidate(ctx, id)
```

以后把多次写入合并到同一个事务时，把清除缓存移到 `Transaction` 成功返回之后。回滚时无需清除。

`internal/module/product/data/product_test.go` 里的 `NewProductRepo()` 改成 `NewProductRepo(idbtest.Cache(t))`，跑一遍测试：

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
