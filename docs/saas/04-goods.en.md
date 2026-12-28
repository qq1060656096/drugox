# 4. Goods: each shop its own

[简体中文](04-goods.md) | English

In this chapter each of the three shops adds goods and then tries to look at those of the others. At the end you see how the code keeps them apart.

## One for each shop

`price` is in cents:

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $A" --json '{"name":"Pen of A","price":1990}'
# {"goods_id":1,"name":"Pen of A","price":1990,"status":1,...}
curl -s localhost:8080/goods -H "Authorization: Bearer $B" --json '{"name":"Cup of B","price":2990}'
# {"goods_id":2,"name":"Cup of B",...}
curl -s localhost:8080/goods -H "Authorization: Bearer $C" --json '{"name":"Umbrella of C","price":3990}'
# {"goods_id":1,"name":"Umbrella of C",...}
```

A and B share a business database, so their goods are in the same table and the IDs go on. C is in the other business database, where the IDs start from 1 again.

## Look at those of the others

Goods number 2 belong to B and are in the same table as those of A. When A looks them up, it is as if they did not exist; the same goes for changing and deleting:

```bash
curl -s localhost:8080/goods/2 -H "Authorization: Bearer $A"
# {...,"status":404,...}
curl -s -X DELETE localhost:8080/goods/2 -H "Authorization: Bearer $A"
# {...,"status":404,...}
```

At the same address, A and C each see their own number 1:

```bash
curl -s localhost:8080/goods/1 -H "Authorization: Bearer $A"
# {"goods_id":1,"name":"Pen of A",...}
curl -s localhost:8080/goods/1 -H "Authorization: Bearer $C"
# {"goods_id":1,"name":"Umbrella of C",...}
```

Putting the tenant ID of another shop in a header does not help, since the tenant only comes from the token:

```bash
curl -s localhost:8080/goods -H "Authorization: Bearer $A" -H 'x-tenant-id: 3'
# {"items":[{"goods_id":1,"name":"Pen of A",...}],"total":1,"page":1,"size":20}
```

## How a request gets to its own data

Take `GET /goods/1` of A:

```text
the request carries a token
  → oauth.RequireLogin   checks the signature, whether the tenant and the account may be used, and notes tenant 1
  → entry                takes the goods ID from the address
  → service              uses idb.Business.WithDB to locate shop_biz_01 for tenant 1
  → biz                  applies the business rules and passes ctx to the repository
  → data                 uses the scoped database and filters by tenant_id = 1 AND goods_id = 1
```

A module has four layers. Those of `goods` are the four directories under `internal/module/goods/`:

| Directory | What it does |
| --- | --- |
| `entry` | The API: parses the request, writes the response |
| `service` | Selects databases, sets transaction boundaries and converts inputs and outputs |
| `biz` | Business rules: validation, default values |
| `data` | Reads and writes the database |

Three steps keep the shops apart.

- **Login**. In `internal/module/goods/module.go`, `Routes` installs `idb.Middleware(a.DB)` to pass the database manager through the context before the login middleware runs.
- **Database selection**. In `service/goods.go`, `GetGoods` calls `idb.Business.WithDB(ctx)` and uses `defer release()` after a successful call. `DeleteGoods` borrows the database for an `idb.Business.Use` callback. `UpdateGoods` uses `idb.Business.Transaction` to update and read the row in one transaction. In each case, `biz` passes the resulting context to the repository.
- **Release functions**. Use `release` for a single database. When borrowing both databases, use `releasePublic` for the shared database and `releaseBusiness` for the business database.
- **Row selection**. In `data/data.go`, `Tenancy = idb.TenantShards` describes how goods are partitioned. In `data/goods.go`, `idb.Business.DB(ctx)` retrieves the business database and `rows` filters by tenant.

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

`idb` only chooses the database and adds no condition to the queries, while several shops share a business database. So every read and write except creating starts from `rows`: leave it out, and you read the data of others. `TestTenantIsolation` in `goods_test.go` checks this.

Next: [5. Add your own module: customers](05-module.en.md)
