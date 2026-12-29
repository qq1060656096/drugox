# 4. 商品：各管各的

简体中文 | [English](04-goods.en.md)

这一章给三家各建一个商品，再试着去看别家的，最后看代码是怎么把它们隔开的。

## 三家各建一个

`price` 的单位是分：

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $A" --json '{"name":"A 的钢笔","price":1990}'
# {"goods_id":1,"name":"A 的钢笔","price":1990,"status":1,...}
curl -s localhost:8080/goods -H "Authorization: Bearer $B" --json '{"name":"B 的茶杯","price":2990}'
# {"goods_id":2,"name":"B 的茶杯",...}
curl -s localhost:8080/goods -H "Authorization: Bearer $C" --json '{"name":"C 的雨伞","price":3990}'
# {"goods_id":1,"name":"C 的雨伞",...}
```

A、B 在同一个业务库，商品在同一张表里，ID 接着编。C 在另一个业务库，ID 又从 1 开始。

## 去看别家的

2 号商品是 B 的，和 A 的在同一张表里。A 去查，和不存在的商品一样；改和删也是：

```bash
curl -s localhost:8080/goods/2 -H "Authorization: Bearer $A"
# {...,"status":404,"detail":"商品不存在",...}
curl -s -X DELETE localhost:8080/goods/2 -H "Authorization: Bearer $A"
# {...,"status":404,"detail":"商品不存在",...}
```

同一个地址，A 和 C 看到的是各自的 1 号商品：

```bash
curl -s localhost:8080/goods/1 -H "Authorization: Bearer $A"
# {"goods_id":1,"name":"A 的钢笔",...}
curl -s localhost:8080/goods/1 -H "Authorization: Bearer $C"
# {"goods_id":1,"name":"C 的雨伞",...}
```

在请求头里写别家的租户 ID 也没有用，租户只从 token 来：

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $A" -H 'x-tenant-id: 3'
# {"items":[{"goods_id":1,"name":"A 的钢笔",...}],"total":1,"page":1,"size":20}
```

## 请求怎么走到自己的数据

以 A 的 `GET /goods/1` 为例：

```text
请求带着 token
  → app / mdb.Default       绑定公共库
  → oauth.RequireLogin      验证 token、租户和账号，写入租户 ID 1
  → idb.BusinessMiddleware  查到 1 号租户在 shop_biz_01，绑定该业务库
  → entry                   从地址里取出商品 ID
  → service                 把 ctx 传给用例
  → biz                     执行业务规则，向仓储传递 ctx
  → data                    用 idb.Business.DB(ctx) 取库，按 tenant_id = 1 AND goods_id = 1 选行
```

一个模块分四层，`goods` 的四层在 `internal/module/goods/` 下的四个目录里：

| 目录 | 管什么 |
| --- | --- |
| `entry` | 接口：解析请求，写响应 |
| `service` | 控制事务边界，转换输入输出 |
| `biz` | 业务规则：校验、默认值 |
| `data` | 读写数据库 |

商家之间的隔离分三步完成。

- **登录**时，`oauth.RequireLogin` 使用 `app` 绑定的公共库。租户身份只取自 token。
- **选库**在登录后进行。`idb.BusinessMiddleware(a.DB, business)` 按 `tenant.db_name` 查登记表，复用该库的连接池。还没有池时，用登记的地址和 `database.business.default` 配置开池。同一请求中的仓储共用选定的池。地址改变后，后续请求自动切换，已选库的请求继续用原池。
- **选行**由仓储负责。`data/data.go` 声明 `Tenancy = idb.TenantShards`。`data/goods.go` 用 `idb.Business.DB(ctx)` 取业务库，`rows` 给查询加上租户条件。

`GetGoods` 和 `DeleteGoods` 直接传 `ctx`。`UpdateGoods` 用 `idb.Business.Transaction` 把更新和读回放在同一个事务里。向下传递回调中的上下文，仓储就能取到该事务。旧池等最后一个请求结束后关闭。

```go
func rows(db *gorm.DB) *gorm.DB {
	q := db.Model(&record{})
	id, err := idb.TenantID(db.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}
```

`idb` 只选库，不替查询加条件，而一个业务库里有好几家。所以除了新建，每条读写都从 `rows` 开始，漏了就会读到别家的数据。`goods_test.go` 的 `TestTenantIsolation` 检查这一点。

下一章：[5. 加自己的模块：客户](05-module.md)
