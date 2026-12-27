# 5. 加自己的模块：客户

简体中文 | [English](05-module.en.md)

商家还想记下自己的客户。这一章生成一个 `customer` 模块，再把它改成和商品一样：放在业务库里，登录后才能用，各家只看得到自己的。

## 生成模块

在终端二执行：

```bash
drugox module new customer
```

它生成 `internal/module/customer/`，带着增删改查、校验、分页和测试，并在 `cmd/app/main.go` 里注册好了。

生成的模块不分租户：表在公共库里，不用登录就能调。下面依次改表、数据层、服务层、登录和测试。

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

## 数据层：取库、选行

把 `internal/module/customer/data/data.go` 整个换成下面的代码。保留取时间的函数，用 `Tenancy` 声明客户表在业务库里。

```go
package data

import (
	"time"

	"shop/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：表在当前租户所在的业务库里，同一个库里再按 tenant_id 列区分租户。
const Tenancy = idb.TenantShards

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
```

`internal/module/customer/data/customer.go` 也整个换成下面的。和生成的比，只有三点不同：

- `record` 多了一列 `TenantID`，`Save` 时填上当前租户；
- 多了 `rows`，别的读写都从它开始；
- 仓储方法统一用 `iscope.DB(ctx, iscope.Business)` 取库，事务由服务控制。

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
func rows(db *gorm.DB) *gorm.DB {
	q := db.Model(&record{})
	id, err := idb.TenantID(db.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}

// customerRepo 是 biz.CustomerRepo 的实现：读写当前租户所在的业务库的表 customers。
type customerRepo struct{}

// NewCustomerRepo 返回在当前租户的业务库上存取的 biz.CustomerRepo。
func NewCustomerRepo() biz.CustomerRepo {
	return &customerRepo{}
}

// Save 给当前租户插入 p，返回保存后的整条记录。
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

// Update 更新当前租户的客户 p.ID，返回更新后的整条记录，没有时返回 biz.ErrNotFound。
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
	rec, err := find(db, p.ID) // 读回整行，也用它判断记录是否存在
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID 返回当前租户的客户 id，没有时返回 biz.ErrNotFound。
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

// List 按 ID 倒序返回当前租户第 page 页的 size 个客户，以及这家的客户总数。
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

// Delete 删除当前租户的客户 id，没有时返回 biz.ErrNotFound。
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

// find 在 db 上读当前租户的客户 id，没有时返回 biz.ErrNotFound。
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

## 服务层：指定业务库和事务边界

在 `internal/module/customer/service/customer.go` 的 import 里加上 `"shop/internal/infra/iscope"`。从 `type CustomerService struct` 到文件末尾换成下面的代码。有返回值时，在回调外声明结果变量，在回调里赋值并返回错误。把回调的 `ctx` 传给 usecase，等 `Use` 或 `Transaction` 成功后再使用结果。只有更新再读回的 `UpdateCustomer` 需要开启事务。`biz` 不用改。

```go
type CustomerService struct {
	uc *biz.CustomerUsecase
}

// NewCustomerService 创建客户服务。
func NewCustomerService(uc *biz.CustomerUsecase) *CustomerService {
	return &CustomerService{uc: uc}
}

// CreateCustomer 新建客户。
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

// UpdateCustomer 更新客户并在同一个事务里读回。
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

// DeleteCustomer 删除客户。
func (s *CustomerService) DeleteCustomer(ctx context.Context, id uint64) error {
	return iscope.Business.Use(ctx, func(ctx context.Context) error {
		return s.uc.DeleteCustomer(ctx, id)
	})
}

// GetCustomer 返回指定的客户。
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

// ListCustomer 返回一页客户。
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

## 登录：不登录进不来

`internal/module/customer/module.go` 里，把 `Module` 整个换成下面的。它依赖 `oauth` 模块，在 `Boot` 里取登录的中间件，在 `Routes` 里先传入数据库管理器，再挂登录中间件。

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
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo()))
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(iscope.Middleware(a.DB))
			r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录
			entry.NewHTTP(svc).Routes(r)
		},
	}
}
```

文件开头的 import 加上 `net/http`、`shop/internal/infra/iscope` 和 `shop/internal/module/oauth`，去掉 `github.com/spf13/cobra`。

命令行里没有登录的人，不知道是哪一家，所以上面去掉了 `Commands`，它的文件也删掉。测试用的数据 `seed` 写在里面，先挪走：

```bash
(echo; grep '^var seed' internal/module/customer/entry/cmd_test.go) >> internal/module/customer/entry/http_test.go
rm internal/module/customer/entry/cmd.go internal/module/customer/entry/cmd_test.go
```

## 测试：检查真的隔开了

服务和 HTTP 测试用内存仓储。在 `internal/module/customer/` 下改两处。

- 在 `service/customer_test.go` 导入 `"shop/internal/infra/iscope"`，把每个 `t.Context()` 换成 `iscope.WithMemoryRepositories(t.Context())`。
- 在 `entry/http_test.go` 导入 `"shop/internal/infra/iscope/iscopetest"`，在 `r.Use(tr.Middleware)` 后加一行 `r.Use(iscopetest.MemoryMiddleware)`。

在 `internal/module/customer/data/customer_test.go` 的 import 里加上 `"context"`，把 `"shop/internal/infra/idbtest"` 换成下面两行。

```go
	"shop/internal/infra/idb/idbtest"
	"shop/internal/infra/iscope/iscopetest"
```

把 `TestRepo` 开头的三行（`_, db := ...` 到 `ctx := ...`）换成下面的代码。把后面的测试代码放在回调里，在 `TestRepo` 最后的 `}` 前面加一行 `})`。

```go
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo()
	iscopetest.Business(t, dbs, 1, func(ctx context.Context) {
```

在文件最后加一个测试，每次换租户都重新建立作用域。

```go
// TestTenantIsolation 检查同一个业务库里的 2 号租户、别的业务库里的 3 号租户，都读不到、改不了、删不掉 1 号的客户。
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
