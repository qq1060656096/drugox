# 9. Go live

[简体中文](09-ship.md) | English

SQLite is only a local file, so it works on one machine only. In this chapter you move to MySQL, replace the development secret, run two instances, and end with a list of what you still have to add before going live.

## Move to MySQL

Stop the service in terminal 1. In terminal 2, generate a MySQL project under the same module path and copy over the modules you have:

```bash
cd ..
drugox new shop-mysql --mod-path shop --profile saas --db mysql
cd shop-mysql
cp -R ../shop/internal/module internal/
cp ../shop/cmd/app/main.go cmd/app/
drugox migrate new customer create_customers --group business --driver mysql
```

The code stays as it is. Only the migrations you wrote yourself have to be written again in the syntax of MySQL: replace the contents of the file you have just created with:

```sql
-- the customers of the shops; every business database has this table
CREATE TABLE customers (
    id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
    tenant_id   BIGINT UNSIGNED NOT NULL,                   -- tenant ID: several shops share a database, so every read and write needs it
    name        VARCHAR(100)    NOT NULL,
    description VARCHAR(2000)   NOT NULL DEFAULT '',
    status      VARCHAR(16)     NOT NULL DEFAULT 'active',  -- active or inactive
    created_at  DATETIME(3)     NOT NULL,
    updated_at  DATETIME(3)     NOT NULL,
    PRIMARY KEY (id),
    KEY idx_customers_tenant (tenant_id, id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4;
```

Start MySQL with Docker and create the tables:

```bash
cp .env.example .env
make up
make init
```

The first `make init` creates tables in both the shared database and the default business database `shop_biz_01`. Run the tests with `make test`, which lets them create temporary databases in this MySQL; a plain `go test` skips the tests that need a database and still prints `ok`. If port 13306 is taken, update `MYSQL_PORT`, `DB_DSN` and `DB_BUSINESS_DSN` together in `.env` before starting MySQL; `make test` takes the port from `MYSQL_PORT` too, so there is nothing else to change.

This page uses a new directory so that you can see what changes and what does not. In a real project, work on a branch in the existing repository, and overwrite the files outside `internal/module`. Overwriting does not remove the files that only SQLite has, so delete `cmd/app/driver.go`, `internal/infra/idbtest/sqlite.go` and the `*.sqlite.sql` files under `migrations/` yourself. The build fails while they are there. Then check with `git diff`, and put back the configuration you changed. Import the data in SQLite into MySQL yourself.

By default all business databases share the credentials in `DB_BUSINESS_DSN`. Use a dedicated account in production. A database can also have its own account, see [a separate account for a business database](08-database.en.md#a-separate-account-for-a-business-database). For a new host, see [chapter 8](08-database.en.md#what-to-write-with-mysql).

## Replace the secret

The signing secret in `.env.example` is in the repository, and anyone who has it can sign a token for any shop. So the application refuses to start with it in production:

```bash
APP_ENV=prod go run ./cmd/app serve
# ... the development secret from .env.example must not be used in prod, ...
```

Generate one of your own:

```bash
openssl rand -base64 48
```

In `.env`, change `APP_ENV` to `prod` and `OAUTH_SIGNING_SECRET` to that output. A real deployment does not use `.env`: set both as environment variables, and keep the secret in the secret store of your platform. All instances have to use the same secret.

## Run two instances

The new databases are empty. The registered business databases and the apps you created are data in a database, they do not come with the code, so do that again:

```bash
go run ./cmd/app tenants database add shop_biz_01 --host 127.0.0.1 --port 13306
go run ./cmd/app tenants database add shop_biz_02 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business
go run ./cmd/app tenants database open shop_biz_01
go run ./cmd/app tenants database open shop_biz_02
go run ./cmd/app apps create customer --name Customers --paid
go run ./cmd/app apps publish customer
```

Go to `shop-mysql/` in terminal 1 and in a new terminal, and start one instance in each:

```bash
go run ./cmd/app serve
HTTP_ADDR=:8081 go run ./cmd/app serve
```

Sign up and log in on 8080; the verification code is in the log of the terminal of 8080:

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000001","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000001","code":"123456","tenant_name":"Shop A","password":"password-of-a"}'
# {"tenant_code":"GS000001"}
go run ./cmd/app apps grant GS000001 customer
A=$(signin GS000001 13800000001 password-of-a | field access_token)
```

The same token works on 8081:

```bash
curl -s localhost:8081/customers -H "Authorization: Bearer $A" --json '{"name":"Alice"}'
# {"id":1,"name":"Alice",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"Alice",...}],"total":1,"page":1,"size":20}
```

With two instances and two business databases, the default connection pools add up to 200, more than the 151 connections MySQL allows by default. There is hardly any traffic here, so they never fill up. Before you go live, make the pools smaller, see [how many connections you need](08-database.en.md#how-many-connections-you-need).

Both instances verify access tokens with the same key and read tenant, account and subscription status from the same shared database. Both must also route customer data to the same business databases.

## What to add before going live

The project does not do the following, so you have to add it yourself:

| What to add | What happens without it | Where |
| --- | --- | --- |
| An SMS service | Users do not get the codes, while everyone who can read the logs sees them | Write a `biz.Sender` in `internal/module/verification/sms` and use it instead of `sms.NewLog` in `NewUsecase` of `verification/module.go` |
| A lock after wrong passwords | Passwords can be tried forever | `internal/module/oauth/biz` |
| A rate limit by IP | Nothing stops someone who sends codes to one number after another | The gateway, or a middleware of your own |
| Cleaning up expired data | The tables of codes and refresh tokens keep growing | A background job |
| Access control by role | Whatever roles employees have, they can do everything except managing employees and roles, and opening and disabling apps | Look up the roles of the account in your module (`roles.NewUsecase`), see [chapter 7](07-employees.en.md#what-it-cannot-do-yet) |
| Changing and resetting passwords | An employee who forgets theirs has to be deleted and created again; the one who signed up cannot get in any more | `internal/module/account` |

The section "Before you go live" in the `README.en.md` of the generated project has the details of the first four.

## Deploy

Every deployment follows the same order:

1. `migrate up`: run the migrations, once and from one place only;
2. start or update every `serve`;
3. When adding databases, register each one, migrate it and then open it for sign-up.
4. on the first deployment, or after adding an app, run `apps create` and `apps publish`.

To build an image, see [chapter 7 of the tutorial](../tutorial/07-ship.en.md); for health checks, graceful shutdown and the full steps to add a business database, see [deployment and operations](../guides/deploy.md) (in Chinese).

That completes the backend of a SaaS: shops sign themselves up, open the apps they use, manage their own data after logging in, and you add business databases and instances as you need them. Next comes your own business: go through [chapter 5](05-module.en.md) for every new module, and add the check of [chapter 6](06-apps.en.md) to those that have to be opened first. For messages and background jobs, see [chapter 3](../tutorial/03-queue.en.md) and [chapter 5](../tutorial/05-outbox.en.md) of the tutorial; for the two kinds of multi-tenancy side by side, see the [architecture overview](../architecture.md#租户从请求走到库) (in Chinese).
