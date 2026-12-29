# 5. Add your own module: customers

[简体中文](05-module.md) | English

The shops also want to keep track of their customers. In this chapter you generate a `customer` module and make it work like the goods: stored in the business databases, only available after a login, with every shop seeing its own customers only.

## Generate the module

In terminal 2:

```bash
drugox module new customer
```

It generates `internal/module/customer/` with create, read, update and delete, validation, pagination and tests, and registers it in `cmd/app/main.go`.

A generated module knows nothing of tenants: its table is in the shared database, and its API needs no login. You will change the table, data layer, service, login and tests. Until you are done, `make test` fails: `cmd/app/routes_test.go` checks every registered module and reports that the customer API works without a login.

## The table: into the business databases

The migration you just generated has not run yet. Remove it and create one in the business group:

```bash
rm migrations/default/*.customer.sqlite.sql
drugox migrate new customer create_customers --group business --driver sqlite
```

> If you have already run `make init` since generating the module, do not remove it: the next `make init` fails when an applied migration is gone. Keep it, run `drugox migrate new customer drop_customers --driver sqlite`, and write `DROP TABLE customers;` in the new file.

It prints the name of the new file, which is in `migrations/business/`. Replace its contents with the following, which has a column `tenant_id` and its index on top of the generated table:

```sql
-- the customers of the shops; every business database has this table
CREATE TABLE customers (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id   INTEGER  NOT NULL,                   -- tenant ID: several shops share a database, so every read and write needs it
    name        TEXT     NOT NULL,
    description TEXT     NOT NULL DEFAULT '',
    status      TEXT     NOT NULL DEFAULT 'active',  -- active or inactive
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL
);

CREATE INDEX idx_customers_tenant ON customers (tenant_id, id);
```

## The data layer: get the database and filter rows

Replace the contents of `internal/module/customer/data/data.go` with the following code. Keep the clock helper and declare that customer rows live in the business database.

```go
package data

import (
	"time"

	"shop/internal/infra/idb"
)

// Tenancy is how the data of this module is separated by tenant: the table is in the business database of the
// current tenant, and the column tenant_id tells the tenants in that database apart.
const Tenancy = idb.TenantShards

// now returns the current time (UTC) truncated to milliseconds, the precision of the columns in the table.
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
```

In `internal/module/customer/data/customer.go`, keep the repository, constructor and field conversions. Replace the `mdb` import with `"shop/internal/infra/idb"`. Change all five calls to `mdb.Default.DB(ctx)` to `idb.Business.DB(ctx)`. Update the comments in `data/doc.go` and above `NewCustomerRepo` to describe the business database.

Add `TenantID uint64` after `ID` in `record`. In `Save`, insert the following after `rec := toRecord(p)`. Use the tenant from the authenticated context. Keep `TenantID` out of the HTTP input.

```go
rec.TenantID, err = idb.TenantID(ctx)
if err != nil {
    return nil, err
}
```

Define `rows` in the same file. A missing tenant makes the query fail. Start a fresh query for each operation, including both the count and page in `List`.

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

| Location | Generated code | Replacement |
| --- | --- | --- |
| `Update` | `db.Model(&record{}).Where(` | `rows(db).Where(` |
| `List` | `db.Model(&record{}).Count(` | `rows(db).Count(` |
| `List` | `db.Order(` | `rows(db).Order(` |
| `Delete` | `db.Where("id = ?", id).Delete(&record{})` | `rows(db).Where("id = ?", id).Delete(&record{})` |
| `find` | `db.Where("id = ?", id).First(&rec)` | `rows(db).Where("id = ?", id).First(&rec)` |

Both `FindByID` and the read after `Update` call `find`. The last change protects both paths.

## The service sets the transaction boundary

In `internal/module/customer/service/customer.go`, replace the `mdb` import with `"shop/internal/infra/idb"`. The generated `UpdateCustomer` already uses a transaction. Switch it to `idb.Business.Transaction` and pass the callback’s `txCtx` to the use case. The update and read then share the tenant transaction. Return the result after the commit succeeds.

```go
func (s *CustomerService) UpdateCustomer(ctx context.Context, in *UpdateCustomerInput) (*CustomerOutput, error) {
    params := biz.UpdateCustomerParams{
        ID: in.ID, Name: in.Name, Description: in.Description, Status: in.Status,
    }
    var p *biz.Customer
    err := idb.Business.Transaction(ctx, func(txCtx context.Context) error {
        var err error
        p, err = s.uc.UpdateCustomer(txCtx, params)
        return err
    })
    if err != nil {
        return nil, err
    }
    out := toCustomerOutput(p)
    return &out, nil
}
```

Leave the other service methods and `biz` unchanged. They pass the request context through to the repository.

## The login: no entry without it

In `internal/module/customer/module.go`, replace `Module` with the code below. It depends on `oauth` and gets the login middleware in `Boot`. The application binds the shared database at entry. The routes authenticate the request before selecting the business database.

```go
// Module returns the customer module, registered in the Modules of app.Options in cmd/app/main.go.
func Module() app.Module {
	// app expects <language>.toml directly under the root of Translations; the path is valid, so fs.Sub cannot fail
	tr, _ := fs.Sub(translations, "translations")
	var (
		business     idb.BusinessConfig
		svc          *service.CustomerService
		requireLogin func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         "customer",
		Requires:     []string{"oauth"}, // registered before this module in main.go
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil {
				return errors.New("customer: database must be configured (see config/config.yaml)")
			}
			mw, err := oauth.RequireLogin(a)
			if err != nil {
				return err
			}
			requireLogin = mw
			if err := a.Config.Decode("database.business.default", &business); err != nil {
				return err
			}
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo()))
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(requireLogin) // before the routes: every endpoint of this module requires a login
			r.Use(idb.BusinessMiddleware(a.DB, business))
			entry.NewHTTP(svc).Routes(r)
		},
	}
}
```

In the imports at the top of the file, add `net/http`, `shop/internal/infra/idb` and `shop/internal/module/oauth`, and remove `github.com/spf13/cobra`.

On the command line nobody is logged in, so there is no telling which shop it is. That is why `Commands` is gone above, and its files go too. They contain `seed`, which the tests use, so move it first:

```bash
(echo; grep '^var seed' internal/module/customer/entry/cmd_test.go) >> internal/module/customer/entry/http_test.go
rm internal/module/customer/entry/cmd.go internal/module/customer/entry/cmd_test.go
```

## The tests: check that they are kept apart

In `service/customer_test.go` and `entry/http_test.go`, replace `"shop/internal/infra/idbtest"` with `"shop/internal/infra/idb/idbtest"`. The in-memory repository tests use `idbtest.MemoryBusiness` and `idbtest.MemoryBusinessMiddleware` in place of `idbtest.Memory` and `idbtest.MemoryMiddleware`.

`TestUpdateCustomerRollback` uses a real repository. Remove the `mdb` import from `service/customer_test.go`. Replace the two lines that open and bind the default database with `dbs := idbtest.Open(t)`, `idbtest.Seed(t, dbs)` and `idbtest.Business(t, dbs, 1, func(ctx context.Context) {`. Keep the repository setup and assertions inside the callback. Close it with `})` before the final brace of the test.

In `internal/module/customer/data/customer_test.go`, remove `"github.com/qq1060656096/drugox/mdb"` and add `"context"` to the imports. Replace `"shop/internal/infra/idbtest"` with the following import.

```go
	"shop/internal/infra/idb/idbtest"
```

Replace the first three lines of `TestRepo` (from `_, db := ...` to `ctx := ...`) with the code below. Keep the rest of the test inside the callback and add `})` before the final `}` of `TestRepo`.

```go
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo()
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
```

Add this test at the end of the file. Bind the business database again for each tenant.

```go
// TestTenantIsolation checks that tenant 2 in the same business database and tenant 3 in another one can neither
// read, change nor delete a customer of tenant 1.
func TestTenantIsolation(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo()
	var id uint64
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		mine, err := repo.Save(ctx, newCustomer(t, biz.CreateCustomerParams{Name: "Alice"}))
		require.NoError(t, err)
		id = mine.ID
	})
	for _, tenant := range []uint64{2, 3} {
		idbtest.Business(t, dbs, tenant, func(ctx context.Context) {
			_, err := repo.FindByID(ctx, id)
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d reads", tenant)
			_, err = repo.Update(ctx, &biz.Customer{ID: id, Name: "stolen", Status: biz.StatusActive})
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d updates", tenant)
			assert.ErrorIs(t, repo.Delete(ctx, id), biz.ErrNotFound, "tenant %d deletes", tenant)
			items, total, err := repo.List(ctx, 1, 20)
			require.NoError(t, err)
			assert.Empty(t, items, "tenant %d lists", tenant)
			assert.Zero(t, total, "tenant %d counts", tenant)
		})
	}
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
		got, err := repo.FindByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "Alice", got.Name)
	})
}
```

Run the tests, and create the table in every business database:

```bash
gofmt -w internal/module/customer
go test ./internal/module/customer/...
make init
```

## See it work

Restart the service in terminal 1. A adds a customer, B does not see it, and without a login there is no entry:

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $A" --json '{"name":"Alice","description":"often buys pens"}'
# {"id":1,"name":"Alice","description":"often buys pens","status":"active",...}
curl -s -X PUT localhost:8080/customers/1 -H "Authorization: Bearer $B" --json '{"name":"Bob"}'
# {...,"status":404,...}
curl -s localhost:8080/customers/1 -H "Authorization: Bearer $A"
# {"id":1,"name":"Alice",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {"items":[],"total":0,"page":1,"size":20}
curl -s localhost:8080/customers
# {...,"status":401,...}
```

Modules with a message queue (`--with-queue`) or a background job (`--with-job`) need a few more changes, described in the package documentation of `internal/infra/idb` in the project: `go doc ./internal/infra/idb`. To add fields or call other modules, see [chapter 2 of the tutorial](../tutorial/02-module.en.md).

Next: [6. Open apps: make customers an app](06-apps.en.md)
