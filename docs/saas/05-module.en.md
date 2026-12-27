# 5. Add your own module: customers

[简体中文](05-module.md) | English

The shops also want to keep track of their customers. In this chapter you generate a `customer` module and make it work like the goods: stored in the business databases, only available after a login, with every shop seeing its own customers only.

## Generate the module

In terminal 2:

```bash
drugox module new customer
```

It generates `internal/module/customer/` with create, read, update and delete, validation, pagination and tests, and registers it in `cmd/app/main.go`.

A generated module knows nothing of tenants: its table is in the shared database, and its API needs no login. You will change the table, data layer, service, login and tests.

## The table: into the business databases

Delete the generated migration of the shared database and create one in the group of the business databases:

```bash
rm migrations/default/*.customer.sqlite.sql
drugox migrate new customer create_customers --group business --driver sqlite
```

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

Replace the whole of `internal/module/customer/data/customer.go` too. It differs from the generated file in only three ways:

- `record` has one more column, `TenantID`, which `Save` sets to the current tenant;
- there is a function `rows`, and every other read and write starts from it;
- Each repository method gets the business database with `iscope.DB(ctx, iscope.Business)`. The service controls transactions.

```go
package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"shop/internal/infra/idb"
	"shop/internal/infra/iscope"
	"shop/internal/module/customer/biz"
)

// record is a row of the table customers. It is separate from biz.Customer so that each can change on its own.
type record struct {
	ID          uint64
	TenantID    uint64
	Name        string
	Description string
	Status      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName returns the table name customers, so that gorm does not derive it from the struct name.
func (record) TableName() string { return "customers" }

// toBiz converts a record to a biz.Customer.
func (rec record) toBiz() *biz.Customer {
	return &biz.Customer{
		ID:          rec.ID,
		Name:        rec.Name,
		Description: rec.Description,
		Status:      rec.Status,
		CreatedAt:   rec.CreatedAt,
		UpdatedAt:   rec.UpdatedAt,
	}
}

// toRecord converts a biz.Customer to a record.
func toRecord(p *biz.Customer) record {
	return record{
		ID:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		Status:      p.Status,
		CreatedAt:   p.CreatedAt,
		UpdatedAt:   p.UpdatedAt,
	}
}

// rows returns the rows of the current tenant in the table customers. Every read and write of this module except
// creating starts from it. Without a tenant the query carries an error and does not run.
func rows(db *gorm.DB) *gorm.DB {
	q := db.Model(&record{})
	id, err := idb.TenantID(db.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}

// customerRepo implements biz.CustomerRepo on the table customers in the business database of the current tenant.
type customerRepo struct{}

// NewCustomerRepo returns a biz.CustomerRepo that stores customers in the current tenant’s business database.
func NewCustomerRepo() biz.CustomerRepo {
	return &customerRepo{}
}

// Save inserts p for the current tenant and returns the whole record as saved.
func (r *customerRepo) Save(ctx context.Context, p *biz.Customer) (*biz.Customer, error) {
	db, err := iscope.DB(ctx, iscope.Business)
	if err != nil {
		return nil, err
	}
	rec := toRecord(p)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return nil, err
	}
	rec.TenantID = tenantID
	if err := db.Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("customer: create: %w", err)
	}
	return rec.toBiz(), nil
}

// Update updates the customer p.ID of the current tenant and returns the whole record. It returns biz.ErrNotFound
// when there is none.
func (r *customerRepo) Update(ctx context.Context, p *biz.Customer) (*biz.Customer, error) {
	db, err := iscope.DB(ctx, iscope.Business)
	if err != nil {
		return nil, err
	}
	err = rows(db).Where("id = ?", p.ID).Updates(map[string]any{
		"name":        p.Name,
		"description": p.Description,
		"status":      p.Status,
		"updated_at":  now(),
	}).Error
	if err != nil {
		return nil, fmt.Errorf("customer: update %d: %w", p.ID, err)
	}
	rec, err := find(db, p.ID) // read the whole row back, which also tells whether it exists
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID returns the customer id of the current tenant, or biz.ErrNotFound when there is none.
func (r *customerRepo) FindByID(ctx context.Context, id uint64) (*biz.Customer, error) {
	db, err := iscope.DB(ctx, iscope.Business)
	if err != nil {
		return nil, err
	}
	rec, err := find(db, id)
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// List returns page number page of the customers of the current tenant, size per page and newest first, and the
// total number of its customers.
func (r *customerRepo) List(ctx context.Context, page, size int) ([]*biz.Customer, int64, error) {
	db, err := iscope.DB(ctx, iscope.Business)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	var recs []record
	if err := rows(db).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("customer: count: %w", err)
	}
	err = rows(db).Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error
	if err != nil {
		return nil, 0, fmt.Errorf("customer: list: %w", err)
	}
	items := make([]*biz.Customer, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete deletes the customer id of the current tenant, or returns biz.ErrNotFound when there is none.
func (r *customerRepo) Delete(ctx context.Context, id uint64) error {
	db, err := iscope.DB(ctx, iscope.Business)
	if err != nil {
		return err
	}
	res := rows(db).Where("id = ?", id).Delete(&record{})
	if res.Error != nil {
		return fmt.Errorf("customer: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return nil
}

// find reads the customer id of the current tenant on db, or returns biz.ErrNotFound when there is none.
func find(db *gorm.DB, id uint64) (record, error) {
	var rec record
	err := rows(db).Where("id = ?", id).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("customer: get %d: %w", id, err)
	}
	return rec, nil
}
```

## The service sets the transaction boundary

In `internal/module/customer/service/customer.go`, add `"shop/internal/infra/iscope"` to the imports. Replace everything from `type CustomerService struct` to the end of the file with the following code. Declare the result outside the callback. Inside it, pass the callback context to the use case, assign the result, and return the error. Use the result only after `Use` or `Transaction` succeeds. Only `UpdateCustomer` needs a transaction. The business layer stays unchanged.

```go
type CustomerService struct {
	uc *biz.CustomerUsecase
}

// NewCustomerService creates the customer service.
func NewCustomerService(uc *biz.CustomerUsecase) *CustomerService {
	return &CustomerService{uc: uc}
}

// CreateCustomer creates a customer.
func (s *CustomerService) CreateCustomer(ctx context.Context, in *CreateCustomerInput) (*CustomerOutput, error) {
	var p *biz.Customer
	err := iscope.Business.Use(ctx, func(ctx context.Context) error {
		var err error
		p, err = s.uc.CreateCustomer(ctx, biz.CreateCustomerParams{Name: in.Name, Description: in.Description, Status: in.Status})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toCustomerOutput(p)
	return &out, nil
}

// UpdateCustomer updates and reads back the customer in one transaction.
func (s *CustomerService) UpdateCustomer(ctx context.Context, in *UpdateCustomerInput) (*CustomerOutput, error) {
	var p *biz.Customer
	err := iscope.Business.Transaction(ctx, func(ctx context.Context) error {
		var err error
		p, err = s.uc.UpdateCustomer(ctx, biz.UpdateCustomerParams{ID: in.ID, Name: in.Name, Description: in.Description, Status: in.Status})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toCustomerOutput(p)
	return &out, nil
}

// DeleteCustomer deletes a customer.
func (s *CustomerService) DeleteCustomer(ctx context.Context, id uint64) error {
	return iscope.Business.Use(ctx, func(ctx context.Context) error {
		return s.uc.DeleteCustomer(ctx, id)
	})
}

// GetCustomer returns the requested customer.
func (s *CustomerService) GetCustomer(ctx context.Context, id uint64) (*CustomerOutput, error) {
	var p *biz.Customer
	err := iscope.Business.Use(ctx, func(ctx context.Context) error {
		var err error
		p, err = s.uc.GetCustomer(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toCustomerOutput(p)
	return &out, nil
}

// ListCustomer returns a page of customers.
func (s *CustomerService) ListCustomer(ctx context.Context, in *ListCustomerInput) (*ListCustomerOutput, error) {
	var page *biz.CustomerPage
	err := iscope.Business.Use(ctx, func(ctx context.Context) error {
		var err error
		page, err = s.uc.ListCustomer(ctx, biz.ListCustomerParams{Page: in.Page, Size: in.Size})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := &ListCustomerOutput{Items: make([]CustomerOutput, 0, len(page.Items)), Total: page.Total, Page: page.Page, Size: page.Size}
	for _, p := range page.Items {
		out.Items = append(out.Items, toCustomerOutput(p))
	}
	return out, nil
}
```

## The login: no entry without it

In `internal/module/customer/module.go`, replace the whole of `Module` with the following. It depends on the `oauth` module, gets the login middleware in `Boot`, and installs it after the database manager middleware in `Routes`.

```go
// Module returns the customer module, registered in the Modules of app.Options in cmd/app/main.go.
func Module() app.Module {
	// app expects <language>.toml directly under the root of Translations; the path is valid, so fs.Sub cannot fail
	tr, _ := fs.Sub(translations, "translations")
	var (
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
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo()))
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(iscope.Middleware(a.DB))
			r.Use(requireLogin) // before the routes: every endpoint of this module requires a login
			entry.NewHTTP(svc).Routes(r)
		},
	}
}
```

In the imports at the top of the file, add `net/http`, `shop/internal/infra/iscope` and `shop/internal/module/oauth`, and remove `github.com/spf13/cobra`.

On the command line nobody is logged in, so there is no telling which shop it is. That is why `Commands` is gone above, and its files go too. They contain `seed`, which the tests use, so move it first:

```bash
(echo; grep '^var seed' internal/module/customer/entry/cmd_test.go) >> internal/module/customer/entry/http_test.go
rm internal/module/customer/entry/cmd.go internal/module/customer/entry/cmd_test.go
```

## The tests: check that they are kept apart

The service and HTTP tests use in-memory repositories. Under `internal/module/customer/`, make these two changes.

- In `service/customer_test.go`, import `"shop/internal/infra/iscope"` and replace each `t.Context()` with `iscope.WithMemoryRepositories(t.Context())`.
- In `entry/http_test.go`, import `"shop/internal/infra/iscope/iscopetest"` and add `r.Use(iscopetest.MemoryMiddleware)` after `r.Use(tr.Middleware)`.

In `internal/module/customer/data/customer_test.go`, add `"context"` to the imports. Replace `"shop/internal/infra/idbtest"` with the following two imports.

```go
	"shop/internal/infra/idb/idbtest"
	"shop/internal/infra/iscope/iscopetest"
```

Replace the first three lines of `TestRepo` (from `_, db := ...` to `ctx := ...`) with the code below. Keep the rest of the test inside the callback and add `})` before the final `}` of `TestRepo`.

```go
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo()
	iscopetest.Business(t, dbs, 1, func(ctx context.Context) {
```

Add this test at the end of the file. Each tenant has a separate scope.

```go
// TestTenantIsolation checks that tenant 2 in the same business database and tenant 3 in another one can neither
// read, change nor delete a customer of tenant 1.
func TestTenantIsolation(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo()
	var id uint64
	iscopetest.Business(t, dbs, 1, func(ctx context.Context) {
		mine, err := repo.Save(ctx, newCustomer(t, biz.CreateCustomerParams{Name: "Alice"}))
		require.NoError(t, err)
		id = mine.ID
	})
	for _, tenant := range []uint64{2, 3} {
		iscopetest.Business(t, dbs, tenant, func(ctx context.Context) {
			_, err := repo.FindByID(ctx, id)
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d reads", tenant)
			_, err = repo.Update(ctx, &biz.Customer{ID: id, Name: "stolen", Status: biz.StatusActive})
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d updates", tenant)
			assert.ErrorIs(t, repo.Delete(ctx, id), biz.ErrNotFound, "tenant %d deletes", tenant)
			_, total, err := repo.List(ctx, 1, 20)
			require.NoError(t, err)
			assert.Zero(t, total, "tenant %d lists", tenant)
		})
	}
	iscopetest.Business(t, dbs, 1, func(ctx context.Context) {
		got, err := repo.FindByID(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, "Alice", got.Name)
	})
}
```

Run the tests, and create the table in every business database:

```bash
go test ./internal/module/customer/...
make init
```

## See it work

Restart the service in terminal 1. A adds a customer, B does not see it, and without a login there is no entry:

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $A" --json '{"name":"Alice","description":"often buys pens"}'
# {"id":1,"name":"Alice","description":"often buys pens","status":"active",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {"items":[],"total":0,"page":1,"size":20}
curl -s localhost:8080/customers
# {...,"status":401,...}
```

Modules with a message queue (`--with-queue`) or a background job (`--with-job`) need a few more changes, described in the package documentation of `internal/infra/idb` in the project: `go doc ./internal/infra/idb`. To add fields or call other modules, see [chapter 2 of the tutorial](../tutorial/02-module.en.md).

Next: [6. Open apps: make customers an app](06-apps.en.md)
