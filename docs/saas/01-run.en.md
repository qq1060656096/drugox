# 1. Run the project

[简体中文](01-run.md) | English

In this chapter you install drugox, generate the project, start the service, and look at what is inside.

## Generate the project

In terminal 1, install the CLI and generate the project:

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@0.4.x
drugox new shop --profile saas
cd shop
```

Then prepare the environment variables and create the tables:

```bash
cp .env.example .env
make init
```

Do not skip `.env`: it holds `OAUTH_SIGNING_SECRET`, the secret that signs the tokens, and without it every command of the application fails.

## Start it

Still in terminal 1:

```bash
go run ./cmd/app serve
```

Open terminal 2, go to `shop/`, and check that the service is there:

```bash
curl -s localhost:8080/healthz
# {"status":"ok","checks":{}}
```

Whenever you have changed the code or the configuration, press Ctrl+C in terminal 1 and run `go run ./cmd/app serve` again. To have it restart by itself, use `make run`.

## Three databases

`make init` created three SQLite files, one shared database and two business databases:

```bash
ls runtime/*.db
# runtime/app.db
# runtime/shop_biz_01.db
# runtime/shop_biz_02.db
```

The databases are configured in the `database` section of `config/config.yaml`, and the tables are defined in `migrations/`, with a directory for each kind of database:

| Directory | Runs in | Tables |
| --- | --- | --- |
| `migrations/default/` | The shared database | Tenants, accounts, employees and roles, verification codes, refresh tokens, apps and which tenant has which |
| `migrations/business/` | Every business database, once each | Goods |

## Eight modules

Every directory under `internal/module/` is a module that takes care of one thing:

| Module | What it does | API | Where its data is |
| --- | --- | --- | --- |
| `verification` | Sends verification codes | `POST /public/sms/send-code` | Shared database |
| `account` | Accounts and passwords | None, other modules use it | Shared database |
| `tenants` | Sign-up, registering business databases | `POST /public/tenant/register` | Shared database |
| `oauth` | Login, renewal, logout, checking tokens | `POST /oauth/token`, `POST /oauth/revoke` | Shared database |
| `roles` | Roles, and which account has which | `/tenant/roles` | Shared database |
| `employees` | Employees and the accounts they log in with | `/tenant/employees` | Shared database |
| `apps` | Apps, and which tenant has which | `/tenant/app-store`, `/tenant/installed-apps` | Shared database |
| `goods` | Goods | Create, read, update and delete on `/goods` | Business databases |

They are registered in `cmd/app/main.go`, where the program starts. The code they share is in `internal/infra/`: `idb` chooses the business database, for example, and `iauth` issues and checks the tokens.

`apps` comes into play in [chapter 6](06-apps.en.md), where a module of your own becomes an app that shops have to open, and `roles` and `employees` in [chapter 7](07-employees.en.md), where a clerk gets an account.

Next: [2. Shops sign up](02-register.en.md)
