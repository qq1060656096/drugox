# 5. 加自己的模块：客户

简体中文 | [English](05-module.en.md)

商家还想记下自己的客户。这一章生成一个 `customer` 模块，再把它改成和商品一样：放在业务库里，登录后才能用，各家只看得到自己的。

## 生成模块

在终端二执行：

```bash
drugox module new customer
```

它生成 `internal/module/customer/`，带着增删改查、校验、分页和测试，并在 `cmd/app/main.go` 里注册好了。

生成的模块不分租户：表在公共库里，不用登录就能调。要改四处：表、数据层、登录、测试。

## 表：放进业务库

删掉生成的公共库迁移，在业务库的分组里新建一个：

```bash
rm migrations/default/*.customer.sqlite.sql
drugox migrate new customer create_customers --group business --driver sqlite
```

它打印出新文件的名字，在 `migrations/business/` 下。把内容换成下面的，比生成的多了 `tenant_id` 列和它的索引：

```sql
-- 商家的客户，每个业务库里各有一张
CREATE TABLE customers (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id   INTEGER  NOT NULL,                   -- 租户 ID：同一个库里有好几家，读写都要带上它
    name        TEXT     NOT NULL,
    description TEXT     NOT NULL DEFAULT '',
    status      TEXT     NOT NULL DEFAULT 'active',  -- active 启用，inactive 停用
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL
);

CREATE INDEX idx_customers_tenant ON customers (tenant_id, id);
```

## 数据层：选库、选行

`internal/module/customer/data/data.go` 整个换成下面的。`Tenancy` 声明表在业务库里，`Data` 里的库换成会按租户选库的 `DB`：

```go
package data

import (
	"context"
	"time"

	"gorm.io/gorm"

	"shop/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：表在当前租户所在的业务库里，同一个库里再按 tenant_id 列区分租户。
const Tenancy = idb.TenantShards

// DB 是业务库，模块里是 idb.New(a.DB, Tenancy)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// Data 是本模块仓储共用的数据源：业务库。
type Data struct {
	db DB
}

// NewData 返回在业务库 db 上读写的 Data。
func NewData(db DB) *Data {
	return &Data{db: db}
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
```

`internal/module/customer/data/customer.go` 也整个换成下面的。和生成的比，只有三点不同：

- `record` 多了一列 `TenantID`，`Save` 时填上当前租户；
- 多了 `rows`，别的读写都从它开始；
- 读写都放进 `Use` 或 `Transaction` 的回调，在里面用选好的库 `tx`。

```go
package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"shop/internal/infra/idb"
	"shop/internal/module/customer/biz"
)

// record 是表 customers 的一行。不直接用 biz.Customer：表结构和领域对象可以各自变化。
type record struct {
	ID          uint64
	TenantID    uint64
	Name        string
	Description string
	Status      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TableName 返回表名 customers，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "customers" }

// toBiz 把 record 转成 biz.Customer。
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

// toRecord 把 biz.Customer 转成 record。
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

// rows 返回当前租户在表 customers 里的行，除了新建，本模块的读写都从它开始。
// 取不到租户时查询带着错误，不会执行。
func rows(tx *gorm.DB) *gorm.DB {
	q := tx.Model(&record{})
	id, err := idb.TenantID(tx.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}

// customerRepo 是 biz.CustomerRepo 的实现：读写当前租户所在的业务库的表 customers。
type customerRepo struct {
	data *Data
}

// NewCustomerRepo 返回在 data 的业务库上存取的 biz.CustomerRepo。
func NewCustomerRepo(data *Data) biz.CustomerRepo {
	return &customerRepo{data: data}
}

// Save 给当前租户插入 p，返回保存后的整条记录。
func (r *customerRepo) Save(ctx context.Context, p *biz.Customer) (*biz.Customer, error) {
	rec := toRecord(p)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		tenantID, err := idb.TenantID(tx.Statement.Context)
		if err != nil {
			return err
		}
		rec.TenantID = tenantID
		return tx.Create(&rec).Error
	})
	if err != nil {
		return nil, fmt.Errorf("customer: create: %w", err)
	}
	return rec.toBiz(), nil
}

// Update 更新当前租户的客户 p.ID，返回更新后的整条记录，没有时返回 biz.ErrNotFound。
func (r *customerRepo) Update(ctx context.Context, p *biz.Customer) (*biz.Customer, error) {
	var rec record
	err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
		err := rows(tx).Where("id = ?", p.ID).Updates(map[string]any{
			"name":        p.Name,
			"description": p.Description,
			"status":      p.Status,
			"updated_at":  now(),
		}).Error
		if err != nil {
			return fmt.Errorf("customer: update %d: %w", p.ID, err)
		}
		rec, err = find(tx, p.ID) // 读回整行，也用它判断记录是否存在
		return err
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID 返回当前租户的客户 id，没有时返回 biz.ErrNotFound。
func (r *customerRepo) FindByID(ctx context.Context, id uint64) (*biz.Customer, error) {
	var rec record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		var err error
		rec, err = find(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// List 按 ID 倒序返回当前租户第 page 页的 size 个客户，以及这家的客户总数。
func (r *customerRepo) List(ctx context.Context, page, size int) ([]*biz.Customer, int64, error) {
	var total int64
	var recs []record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		if err := rows(tx).Count(&total).Error; err != nil {
			return err
		}
		return rows(tx).Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error
	})
	if err != nil {
		return nil, 0, fmt.Errorf("customer: list: %w", err)
	}
	items := make([]*biz.Customer, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete 删除当前租户的客户 id，没有时返回 biz.ErrNotFound。
func (r *customerRepo) Delete(ctx context.Context, id uint64) error {
	return r.data.db.Use(ctx, func(tx *gorm.DB) error {
		res := rows(tx).Where("id = ?", id).Delete(&record{})
		if res.Error != nil {
			return fmt.Errorf("customer: delete %d: %w", id, res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrNotFound
		}
		return nil
	})
}

// find 在 tx 上读当前租户的客户 id，没有时返回 biz.ErrNotFound。
func find(tx *gorm.DB, id uint64) (record, error) {
	var rec record
	err := rows(tx).Where("id = ?", id).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("customer: get %d: %w", id, err)
	}
	return rec, nil
}
```

## 登录：不登录进不来

`internal/module/customer/module.go` 里，把 `Module` 整个换成下面的。它依赖 `oauth` 模块，在 `Boot` 里取登录的中间件，在 `Routes` 里先挂上：

```go
// Module 返回 customer 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		svc          *service.CustomerService
		requireLogin func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         "customer",
		Requires:     []string{"oauth"}, // 这些模块在 main.go 里要注册在前面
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
			d := data.NewData(idb.New(a.DB, data.Tenancy)) // 当前租户所在的业务库
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo(d)))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) {
			r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录
			entry.NewHTTP(svc).Routes(r)
		},
	}
}
```

文件开头的 import 加上 `net/http`、`shop/internal/infra/idb` 和 `shop/internal/module/oauth`，去掉 `github.com/spf13/cobra`。

命令行里没有登录的人，不知道是哪一家，所以上面去掉了 `Commands`，它的文件也删掉。测试用的数据 `seed` 写在里面，先挪走：

```bash
(echo; grep '^var seed' internal/module/customer/entry/cmd_test.go) >> internal/module/customer/entry/http_test.go
rm internal/module/customer/entry/cmd.go internal/module/customer/entry/cmd_test.go
```

## 测试：检查真的隔开了

`internal/module/customer/data/customer_test.go` 改两处。import 里的 `shop/internal/infra/idbtest` 换成这两行：

```go
	"shop/internal/infra/idb"
	"shop/internal/infra/idb/idbtest"
```

`TestRepo` 开头的三行（`_, db := ...` 到 `ctx := ...`）换成：

```go
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs) // 1、2 号租户在 shop_biz_01，3 号在 shop_biz_02
	repo := NewCustomerRepo(NewData(idb.New(dbs, Tenancy)))
	ctx := idbtest.Context(t, 1)
```

再在文件最后加一个测试：

```go
// TestTenantIsolation 检查同一个业务库里的 2 号租户、别的业务库里的 3 号租户，都读不到、改不了、删不掉 1 号的客户。
func TestTenantIsolation(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo(NewData(idb.New(dbs, Tenancy)))
	mine, err := repo.Save(idbtest.Context(t, 1), newCustomer(t, biz.CreateCustomerParams{Name: "Alice"}))
	require.NoError(t, err)

	for _, tenant := range []uint64{2, 3} {
		ctx := idbtest.Context(t, tenant)
		_, err := repo.FindByID(ctx, mine.ID)
		assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d reads", tenant)
		_, err = repo.Update(ctx, &biz.Customer{ID: mine.ID, Name: "stolen", Status: biz.StatusActive})
		assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d updates", tenant)
		assert.ErrorIs(t, repo.Delete(ctx, mine.ID), biz.ErrNotFound, "tenant %d deletes", tenant)
		_, total, err := repo.List(ctx, 1, 20)
		require.NoError(t, err)
		assert.Zero(t, total, "tenant %d lists", tenant)
	}
	got, err := repo.FindByID(idbtest.Context(t, 1), mine.ID)
	require.NoError(t, err)
	assert.Equal(t, "Alice", got.Name)
}
```

跑测试，再给每个业务库建表：

```bash
go test ./internal/module/customer/...
make init
```

## 看看效果

在终端一重启服务。A 记一个客户，B 看不到，没登录的进不来：

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $A" --json '{"name":"王小明","description":"常买钢笔"}'
# {"id":1,"name":"王小明","description":"常买钢笔","status":"active",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {"items":[],"total":0,"page":1,"size":20}
curl -s localhost:8080/customers
# {...,"status":401,...}
```

带消息队列（`--with-queue`）、后台任务（`--with-job`）的模块还要多改几处，见项目里 `internal/infra/idb` 的包文档：`go doc ./internal/infra/idb`。要加字段、调用别的模块，见[教程第 2 章](../tutorial/02-module.md)。

下一章：[6. 开通应用：把客户做成应用](06-apps.md)
