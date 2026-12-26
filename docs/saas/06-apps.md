# 6. 开通应用：把客户做成应用

简体中文 | [English](06-apps.en.md)

现在注册了就能用客户管理。平台想让商家开通了才能用，以后还能收费。这一章把它做成一个应用。客户模块的业务代码和表都不用改，只在 `module.go` 里加一道检查。

开通这件事由 `apps` 模块管，项目里已经有了。先分清两样东西，它们都在公共库里：

| | 是什么 | 谁来改 |
| --- | --- | --- |
| 应用 | 一项要开通了才能用的功能，如客户管理 | 平台，用命令 `apps` |
| 开通记录 | 哪家开通了哪个应用，能停用、能到期 | 商家的管理员安装免费的应用，停用、启用开通了的应用；收费的由平台开通，到期时间只有平台能改 |

## 建应用，上架

在终端二执行：

```bash
go run ./cmd/app apps create customer --name 客户管理
# "code": "customer",
# "charge_type": 1,
# "status": 1,
go run ./cmd/app apps publish customer
# "status": 2,
```

`customer` 是应用的编码，定了不能改，下面的代码按它检查。`charge_type` 是 1 表示免费。新建的应用是草稿（`status` 是 1），商家看不到；上架（2）以后才能开通。

## 给接口加上检查

`internal/module/customer/module.go` 里，把 `Module` 再整个换成下面的。和上一章的比，`Requires` 多了 `apps`，`Boot` 里用 `apps.RequireApp` 取一个中间件，`Routes` 里把它挂在登录后面：

```go
// Module 返回 customer 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		svc          *service.CustomerService
		requireLogin func(http.Handler) http.Handler
		requireApp   func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         "customer",
		Requires:     []string{"oauth", "apps"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) (err error) {
			if a.DB == nil {
				return errors.New("customer: database must be configured (see config/config.yaml)")
			}
			d := data.NewData(idb.New(a.DB, data.Tenancy)) // 当前租户所在的业务库
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo(d)))
			if requireLogin, err = oauth.RequireLogin(a); err != nil {
				return err
			}
			requireApp, err = apps.RequireApp(a, "customer") // customer 是应用的编码
			return err
		},
		Routes: func(r chi.Router, _ *app.App) {
			r.Use(requireLogin, requireApp) // 先登录，才知道查哪一家开通了没有
			entry.NewHTTP(svc).Routes(r)
		},
	}
}
```

文件开头的 import 加上 `shop/internal/module/apps`。

两个中间件的顺序不能反：要先知道是哪一家，才能查这家开通了没有。中间件各种情况的测试在 `apps` 模块里，这里确认能编译就行：

```bash
go build ./...
```

## 没开通进不来

在终端一重启服务。A 上一章记过王小明，现在进不去了：

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {...,"status":403,"detail":"请先开通应用 customer",...,"code":"APP_NOT_INSTALLED",...}
```

## A 开通

A 到应用商店里看看，安装它。安装、停用、启用只有商家的管理员能做，查看任何登录的账号都行。注册人就是管理员，这里的 `$A`、`$B` 都是注册人的 token，员工见[第 7 章](07-employees.md)。

```bash
curl -s localhost:8080/tenant/app-store -H "Authorization: Bearer $A"
# {"items":[{"code":"customer","name":"客户管理",...,"installed":false}]}
curl -s -X POST localhost:8080/tenant/app-store/customer/install -H "Authorization: Bearer $A"
# {"code":"customer","name":"客户管理",...,"status":1,"expires_at":null,...,"available":true}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"王小明",...}],"total":1,"page":1,"size":20}
```

王小明还在：开通只决定能不能进，不动数据。开通是各家自己的事，B 还是进不去客户管理，商品照常用：

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {...,"status":403,...,"code":"APP_NOT_INSTALLED",...}
curl -s localhost:8080/goods -H "Authorization: Bearer $B"
# {"items":[{"goods_id":2,"name":"B 的茶杯",...}],"total":1,"page":1,"size":20}
```

## 停用和启用

商家可以自己停用开通了的应用。数据留着，启用后照旧：

```bash
curl -s -X POST localhost:8080/tenant/installed-apps/customer/disable -H "Authorization: Bearer $A"
# {"code":"customer",...,"status":2,...,"available":false,"unavailable_reason":"disabled_by_tenant"}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {...,"status":403,"detail":"应用 customer 停用着，请先启用",...,"code":"APP_SUBSCRIPTION_DISABLED",...}
curl -s -X POST localhost:8080/tenant/installed-apps/customer/enable -H "Authorization: Bearer $A"
# {"code":"customer",...,"status":1,...,"available":true}
```

## 收费应用由平台开通

客户管理开始收费了。已经开通的 A 照常用，别的商家只能由平台开通。B 自己装会被拒绝：

```bash
go run ./cmd/app apps update customer --paid
# "charge_type": 2,
curl -s -X POST localhost:8080/tenant/app-store/customer/install -H "Authorization: Bearer $B"
# {...,"status":409,"detail":"这是收费应用，请联系平台开通",...,"code":"APP_PAID",...}
```

B 付了钱，平台给它开通，带上到期时间：

```bash
go run ./cmd/app apps grant GS000002 customer --expires-at 2030-01-01T00:00:00Z
# "expires_at": "2030-01-01T00:00:00Z",
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {"items":[],"total":0,"page":1,"size":20}
```

到期以后接口返回 403（`APP_EXPIRED`），再执行一次 `apps grant`，换成新的到期时间就续上了。项目不带支付：钱怎么收、收到以后怎么开通，要自己做。

应用之间还能设依赖，应用还可以停售、停用，见项目 `README.md` 的“开通应用”一节。

下一章：[7. 员工和角色](07-employees.md)
