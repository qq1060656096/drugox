# 5. 加自己的模块：客户

简体中文 | [English](05-module.en.md)

商家还想记下自己的客户。这一章生成一个 `customer` 模块，再把它改成和商品一样：放在业务库里，登录后才能用，各家只看得到自己的。

## 生成模块

在终端二执行：

```bash
drugox module new customer
```

它生成 `internal/module/customer/`，带着增删改查、校验、分页和测试，并在 `cmd/app/main.go` 里注册好了。

生成的模块不分租户：表在公共库里，不用登录就能调。下面依次改表、数据层、服务层、登录和测试。改完之前 `make test` 不通过：`cmd/app/routes_test.go` 检查每个注册了的模块，发现客户接口不用登录就报错。

## 表：放进业务库

刚生成的公共库迁移还没执行，删掉它，在业务库分组里新建迁移：

```bash
rm migrations/default/*.customer.sqlite.sql
drugox migrate new customer create_customers --group business --driver sqlite
```

> 生成之后已经执行过 `make init` 的话不要删：删掉执行过的迁移，下次 `make init` 会报错。留着它，再执行 `drugox migrate new customer drop_customers --driver sqlite`，在新文件里写 `DROP TABLE customers;`。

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

在 `internal/module/customer/data/customer.go` 中保留生成的仓储、构造函数和字段转换。把 `mdb` 的导入换成 `"shop/internal/infra/idb"`，把 5 处 `mdb.Default.DB(ctx)` 都换成 `idb.Business.DB(ctx)`。同步更新 `data/doc.go` 和 `NewCustomerRepo` 上方关于默认库的注释。

在 `record` 的 `ID` 后加一行 `TenantID uint64`。在 `Save` 的 `rec := toRecord(p)` 之后插入下面几行。租户 ID 从登录后的上下文读取，HTTP 入参里不开放这个字段。

```go
rec.TenantID, err = idb.TenantID(ctx)
if err != nil {
    return nil, err
}
```

在同一个文件中加上 `rows`。取不到租户时让查询失败。每条 SQL 都从 `rows(db)` 开始，分页查询的总数和列表要分别加条件。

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

| 位置 | 原代码 | 改为 |
| --- | --- | --- |
| `Update` | `db.Model(&record{}).Where(` | `rows(db).Where(` |
| `List` | `db.Model(&record{}).Count(` | `rows(db).Count(` |
| `List` | `db.Order(` | `rows(db).Order(` |
| `Delete` | `db.Where("id = ?", id).Delete(&record{})` | `rows(db).Where("id = ?", id).Delete(&record{})` |
| `find` | `db.Where("id = ?", id).First(&rec)` | `rows(db).Where("id = ?", id).First(&rec)` |

`FindByID` 和 `Update` 更新后的读回都调用 `find`，最后一处修改同时保护这两条路径。

## 服务层：控制事务边界

在 `internal/module/customer/service/customer.go` 里把 `mdb` 的导入换成 `"shop/internal/infra/idb"`。生成的 `UpdateCustomer` 已经有事务，把它改成 `idb.Business.Transaction`。继续把回调的 `txCtx` 传给用例，让更新和读回共用租户业务库事务，提交成功后才返回结果。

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

其他服务方法和 `biz` 保持原样，继续把请求的 `ctx` 传给仓储。

## 登录：不登录进不来

把 `internal/module/customer/module.go` 里的 `Module` 整个换成下面的代码。它依赖 `oauth` 模块，在 `Boot` 中取登录中间件。`app` 已在入口绑定公共库。路由先验证登录，再按登录身份绑定业务库。

```go
// Module 返回 customer 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		business     idb.BusinessConfig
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
			if err := a.Config.Decode("database.business.default", &business); err != nil {
				return err
			}
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo()))
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录
			r.Use(idb.BusinessMiddleware(a.DB, business))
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

在 `service/customer_test.go` 和 `entry/http_test.go` 把 `"shop/internal/infra/idbtest"` 换成 `"shop/internal/infra/idb/idbtest"`。使用内存仓储的测试把 `idbtest.Memory` 和 `idbtest.MemoryMiddleware` 分别改为 `idbtest.MemoryBusiness` 和 `idbtest.MemoryBusinessMiddleware`。

`TestUpdateCustomerRollback` 用真实仓储。删掉 `service/customer_test.go` 的 `mdb` 导入。把测试开头创建并绑定默认库的两行换成 `dbs := idbtest.Open(t)`、`idbtest.Seed(t, dbs)` 和 `idbtest.Business(t, dbs, 1, func(ctx context.Context) {`。把创建仓储和检查回滚的代码留在回调里，在测试末尾的 `}` 前加一行 `})`。

在 `internal/module/customer/data/customer_test.go` 的 import 里删掉 `"github.com/qq1060656096/drugox/mdb"`，加上 `"context"`，把 `"shop/internal/infra/idbtest"` 换成下面这一行。

```go
	"shop/internal/infra/idb/idbtest"
```

把 `TestRepo` 开头的三行（`_, db := ...` 到 `ctx := ...`）换成下面的代码。把后面的测试代码放在回调里，在 `TestRepo` 最后的 `}` 前面加一行 `})`。

```go
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	repo := NewCustomerRepo()
	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
```

在文件最后加一个测试，每次换租户都重新绑定业务库。

```go
// TestTenantIsolation 检查同一个业务库里的 2 号租户、别的业务库里的 3 号租户，都读不到、改不了、删不掉 1 号的客户。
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

跑测试，再给每个业务库建表：

```bash
gofmt -w internal/module/customer
go test ./internal/module/customer/...
make init
```

## 看看效果

在终端一重启服务。A 记一个客户，B 看不到，没登录的进不来：

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $A" --json '{"name":"王小明","description":"常买钢笔"}'
# {"id":1,"name":"王小明","description":"常买钢笔","status":"active",...}
curl -s -X PUT localhost:8080/customers/1 -H "Authorization: Bearer $B" --json '{"name":"Bob"}'
# {...,"status":404,...}
curl -s localhost:8080/customers/1 -H "Authorization: Bearer $A"
# {"id":1,"name":"王小明",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {"items":[],"total":0,"page":1,"size":20}
curl -s localhost:8080/customers
# {...,"status":401,...}
```

带消息队列（`--with-queue`）、后台任务（`--with-job`）的模块还要多改几处，见项目里 `internal/infra/idb` 的包文档：`go doc ./internal/infra/idb`。要加字段、调用别的模块，见[教程第 2 章](../tutorial/02-module.md)。

下一章：[6. 开通应用：把客户做成应用](06-apps.md)
