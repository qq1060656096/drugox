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
  → oauth.RequireLogin   检查签名，查租户和账号能不能用，记下当前租户是 1
  → entry                从地址里取出商品 ID
  → service → biz        业务规则
  → data                 先选库：查公共库，1 号租户在 shop_biz_01
                         再选行：WHERE tenant_id = 1 AND goods_id = 1
```

一个模块分四层，`goods` 的四层在 `internal/module/goods/` 下的四个目录里：

| 目录 | 管什么 |
| --- | --- |
| `entry` | 接口：解析请求，写响应 |
| `service` | 把接口的输入输出和业务对象互相转换 |
| `biz` | 业务规则：校验、默认值 |
| `data` | 读写数据库 |

隔开商家的只有两处，都值得看一眼：

- **要登录**：`internal/module/goods/module.go` 的 `Routes` 里，`r.Use(requireLogin)` 写在注册接口前面。
- **选库、选行**：在 `internal/module/goods/data/`。`data.go` 用 `Tenancy = idb.TenantShards` 声明表在业务库里，`idb` 就会按当前租户选库；`goods.go` 的 `rows` 加上租户的条件：

```go
func rows(tx *gorm.DB) *gorm.DB {
	q := tx.Model(&record{})
	id, err := idb.TenantID(tx.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}
```

`idb` 只选库，不替查询加条件，而一个业务库里有好几家。所以除了新建，每条读写都从 `rows` 开始，漏了就会读到别家的数据。`goods_test.go` 的 `TestTenantIsolation` 检查这一点。

下一章：[5. 加自己的模块：客户](05-module.md)
