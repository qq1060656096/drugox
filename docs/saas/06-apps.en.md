# 6. Open apps: make customers an app

[简体中文](06-apps.md) | English

So far every shop that signs up can use the customers. The platform wants shops to open the feature before they use it, and later to charge for it. In this chapter you make it an app. The business code and the table of the customer module stay as they are: you add one check in `module.go`.

The module `apps`, which the project already has, takes care of this. Tell two things apart first; both are kept in the shared database:

| | What it is | Who changes it |
| --- | --- | --- |
| App | A feature a tenant has to open before using it, such as the customers | The platform, with the command `apps` |
| Subscription | Which shop has opened which app; it can be disabled and can expire | The administrator of the shop installs free apps and disables or enables the ones it has; the platform opens paid ones, and only it sets when they expire |

## Create the app and publish it

In terminal 2:

```bash
go run ./cmd/app apps create customer --name Customers
# "code": "customer",
# "charge_type": 1,
# "status": 1,
go run ./cmd/app apps publish customer
# "status": 2,
```

`customer` is the code of the app. It cannot be changed, and the code below checks by it. `charge_type` 1 means free. A new app is a draft (`status` 1) that shops do not see; they can open it once it is on sale (2).

## Add the check to the API

In `internal/module/customer/module.go`, replace `Module` once more with the one below. Compared with the last chapter, `Requires` has `apps` too, `Boot` gets a middleware from `apps.RequireApp`, and `Routes` puts it after the login:

```go
// Module returns the customer module, registered in the Modules of app.Options in cmd/app/main.go.
func Module() app.Module {
	// app expects <language>.toml directly under the root of Translations; the path is valid, so fs.Sub cannot fail
	tr, _ := fs.Sub(translations, "translations")
	var (
		svc          *service.CustomerService
		requireLogin func(http.Handler) http.Handler
		requireApp   func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         "customer",
		Requires:     []string{"oauth", "apps"}, // registered before this module in main.go
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) (err error) {
			if a.DB == nil {
				return errors.New("customer: database must be configured (see config/config.yaml)")
			}
			d := data.NewData(idb.New(a.DB, data.Tenancy)) // the business database of the current tenant
			svc = service.NewCustomerService(biz.NewCustomerUsecase(data.NewCustomerRepo(d)))
			if requireLogin, err = oauth.RequireLogin(a); err != nil {
				return err
			}
			requireApp, err = apps.RequireApp(a, "customer") // customer is the code of the app
			return err
		},
		Routes: func(r chi.Router, _ *app.App) {
			r.Use(requireLogin, requireApp) // log in first: the check needs to know which shop it is
			entry.NewHTTP(svc).Routes(r)
		},
	}
}
```

Add `shop/internal/module/apps` to the imports at the top of the file.

The order of the two middlewares matters: you need to know which shop is calling before you can check what it has opened. The cases of the middleware are tested in the module `apps`, so here it is enough to see that the project builds:

```bash
go build ./...
```

## Without the app you do not get in

Restart the service in terminal 1. A recorded Alice in the last chapter, and can no longer get to her:

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {...,"status":403,...,"code":"APP_NOT_INSTALLED",...}
```

## A opens it

A looks at the app store and installs the app. Only an administrator of the shop can install, disable and enable apps; any account that has logged in can look. Whoever signed up is an administrator, and `$A` and `$B` here are the tokens of those who signed up; for employees see [chapter 7](07-employees.en.md).

```bash
curl -s localhost:8080/tenant/app-store -H "Authorization: Bearer $A"
# {"items":[{"code":"customer","name":"Customers",...,"installed":false}]}
curl -s -X POST localhost:8080/tenant/app-store/customer/install -H "Authorization: Bearer $A"
# {"code":"customer","name":"Customers",...,"status":1,"expires_at":null,...,"available":true}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"Alice",...}],"total":1,"page":1,"size":20}
```

Alice is still there: opening an app only decides who gets in, and leaves the data alone. Every shop opens its own, so B still cannot use the customers, while its goods work as before:

```bash
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {...,"status":403,...,"code":"APP_NOT_INSTALLED",...}
curl -s localhost:8080/goods -H "Authorization: Bearer $B"
# {"items":[{"goods_id":2,"name":"Cup of B",...}],"total":1,"page":1,"size":20}
```

## Disable and enable

A shop can disable an app it has opened. The data is kept, and everything is as before once it is enabled again:

```bash
curl -s -X POST localhost:8080/tenant/installed-apps/customer/disable -H "Authorization: Bearer $A"
# {"code":"customer",...,"status":2,...,"available":false,"unavailable_reason":"disabled_by_tenant"}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {...,"status":403,...,"code":"APP_SUBSCRIPTION_DISABLED",...}
curl -s -X POST localhost:8080/tenant/installed-apps/customer/enable -H "Authorization: Bearer $A"
# {"code":"customer",...,"status":1,...,"available":true}
```

## The platform opens paid apps

The customers now cost money. A, which has the app, keeps using it; any other shop gets it from the platform only. B is refused when it tries to install it:

```bash
go run ./cmd/app apps update customer --paid
# "charge_type": 2,
curl -s -X POST localhost:8080/tenant/app-store/customer/install -H "Authorization: Bearer $B"
# {...,"status":409,...,"code":"APP_PAID",...}
```

B has paid, so the platform opens the app for it, with a time when it expires:

```bash
go run ./cmd/app apps grant GS000002 customer --expires-at 2030-01-01T00:00:00Z
# "expires_at": "2030-01-01T00:00:00Z",
curl -s localhost:8080/customers -H "Authorization: Bearer $B"
# {"items":[],"total":0,"page":1,"size":20}
```

After it expires the API returns 403 (`APP_EXPIRED`); run `apps grant` again with a new time to renew. The project has no payments: how the money is collected, and how the app is opened once it arrives, is yours to build.

Apps can also depend on each other, be taken off sale or be disabled, see "Open apps" in the project's `README.en.md`.

Next: [7. Employees and roles](07-employees.en.md)
