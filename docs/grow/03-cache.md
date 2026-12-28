# 3. 逛的人多了：加缓存

简体中文 | [English](03-cache.en.md)

**遇到了什么**：热门的商品反复被查，每次都读数据库。

**怎么做**：给项目加上缓存，让 `product` 模块查商品时先读缓存。项目生成时没有缓存，现在加上：

```bash
drugox cache add memory
```

缓存只是 `data` 包的事，接口和业务规则都不用改。

## 读的时候先读缓存

在 `internal/module/product/data/product.go` 中导入 `github.com/qq1060656096/drugox/mcache`，替换仓储类型和构造函数。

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

## 改完以后删掉缓存

还是这个文件，`Update` 的最后一行 `return rec.toBiz(), nil` 换成：

```go
	return rec.toBiz(), r.cache.Delete(ctx, cacheKey(p.ID))
```

`Delete` 的最后一行 `return nil` 换成：

```go
	return r.cache.Delete(ctx, cacheKey(id))
```

`internal/module/product/data/product_test.go` 里的 `NewProductRepo()` 改成 `NewProductRepo(idbtest.Cache(t))`，跑一遍测试：

```bash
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
