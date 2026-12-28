# 8. Add a business database

[简体中文](08-database.md) | English

More and more shops sign up, and the two business databases are filling up. In this chapter you add a third one, and new shops go there. Not a line of business code changes.

**The order matters**: let the program know the new database first, and let new shops in last.

## Choose how to add it

Each business database has a unique name in the `business` group and its own pool. Several shops may use the same database. Adding a shop to an existing database uses the existing pool.

SQLite uses one file per database. Add a direct connection as shown below. With MySQL you can also derive a connection from an existing configuration once the database and tables exist. See [the MySQL example](#what-to-write-with-mysql).

## Let the program know the new database

Under `database.business` in `config/config.yaml`, add a connection modelled on `shop_biz_02`:

```yaml
    shop_biz_03:
      driver: sqlite
      dsn: "runtime/shop_biz_03.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
      max_open_conns: 1
```

Run the migrations in terminal 2. The new business database gets tables for goods and customers, plus a `sequence` table. Allocate a business number in the same transaction that saves the record so a failed write rolls back the counter too. Tenant and account numbers still come from the shared database.

```bash
make init
```

Restart the service in terminal 1.

## Let new shops in

Stop assigning new tenants to `shop_biz_02`, then register the new database. Existing shops keep using `shop_biz_02`.

```bash
go run ./cmd/app tenants database close shop_biz_02
go run ./cmd/app tenants database add shop_biz_03 --accept-new-tenant
```

Sign up shop D, again with the code from the log in terminal 1:

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000004","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000004","code":"123456","tenant_name":"Shop D","password":"password-of-d"}'
# {"tenant_code":"GS000004"}
go run ./cmd/app tenants database list
# "name": "shop_biz_03",
# "tenant_count": 1
```

D can use goods at once. The customers are a paid app now, so the platform has to open it for D. The customers of D are then kept in the new database, and the data of A is still in its own:

```bash
go run ./cmd/app apps grant GS000004 customer
D=$(signin GS000004 13800000004 password-of-d | field access_token)
curl -s localhost:8080/customers -H "Authorization: Bearer $D" --json '{"name":"Bob"}'
# {"id":1,"name":"Bob",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"Alice",...}],"total":1,"page":1,"size":20}
```

## What to write with MySQL

[Chapter 9](09-ship.en.md) uses MySQL. Create `shop_biz_03` on the chosen instance and add this entry under `database.business`.

```yaml
    shop_biz_03:
      driver: mysql
      dsn: "${DB_BUSINESS3_DSN}"
      max_open_conns: 25
```

The DSN in `.env` includes the database name. Change the address and credentials when using a different instance.

```dotenv
DB_BUSINESS3_DSN=root:drugox@tcp(127.0.0.1:13306)/shop_biz_03?parseTime=true&loc=UTC&charset=utf8mb4
```

Run `make init` to create the tables. Choose one of the following ways to register `shop_biz_03`. Register it only once.

**For a direct connection**, keep this configuration on every instance, restart them all and run `go run ./cmd/app tenants database add shop_biz_03 --accept-new-tenant`. Skip this command if you plan to derive the connection.

**Deriving a connection** is another option for a database that already has all its tables. Keep the direct entry in the migration configuration. In the service configuration, replace the new direct entry with a source under `database.cluster`. A direct entry of the same name takes priority. The source must have access to the new database.

```yaml
  cluster:
    cluster_1:
      driver: mysql
      dsn: "${DB_BUSINESS1_DSN}"
      max_open_conns: 25
```

After restarting all instances, use this registration command instead of the direct one.

```bash
go run ./cmd/app tenants database add shop_biz_03 --connection cluster_1 --accept-new-tenant
```

The registry stores `cluster_1` in `business_database.connection_name`. On first access, each process derives the DSN with `WithDatabase` and registers the pool with `AddConn`. Registration creates neither databases nor tables. Migration processes need their own list of targets.

## Why registering comes last

Once a database is registered, a new shop may be put there at any moment. A process that has not been restarted by then does not know the database, and requests of that shop return 500. When you run several instances, restart all of them before you register it.

The database of a shop is decided at sign-up and does not change; the project has no tool to move a shop to another one either. So add a new database and close the old one while it is filling up, not when it is full.

Next: [9. Go live](09-ship.en.md)
