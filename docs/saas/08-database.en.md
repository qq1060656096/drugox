# 8. Add a business database

[简体中文](08-database.md) | English

More and more shops sign up, and the two business databases are filling up. In this chapter you add a third one, and new shops go there. Not a line of business code changes.

**The order matters**: let the program know the new database first, and let new shops in last.

## Choose how to add it

There are two ways to write the new database into the configuration:

| | Add a connection | Add the name to `db_names` of an existing connection |
| --- | --- | --- |
| Where the new database is | A SQLite file of its own, or another database instance | On the same instance as the existing business databases |
| Connection pool | The new connection has its own | Shared with the business databases on that instance |
| When to use it | With SQLite; or when the instance runs out of CPU, disk or connections | One database is too big, but the instance has room |

The project of this chapter uses SQLite, where a database is a file, so adding a connection is the only way, and the steps below do that. With MySQL you usually add to `db_names` first and add a connection when the instance cannot keep up, see [What to write with MySQL](#what-to-write-with-mysql). Only this step differs: creating the tables, restarting and registering are the same.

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

Close `shop_biz_02` and register the new database:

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

[Chapter 9](09-ship.en.md) moves to MySQL. The existing business databases are then all on one instance, the connection `cluster_1` in the configuration.

**A database on the same instance**: create it on that instance, then add its name to `db_names`:

```sql
CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4;
```

```yaml
      db_names: [shop_biz_01, shop_biz_02, shop_biz_03]
```

**Another instance**: create the database on the new instance, then add a connection `cluster_2` under `database.business`, modelled on `cluster_1`, that lists only the databases on the new instance:

```yaml
    cluster_2:
      driver: mysql
      dsn: "${DB_CLUSTER2_DSN}" # without a database name; the value is in .env
      max_idle_conns: 50
      max_open_conns: 50
      conn_max_lifetime: 3600
      conn_max_idle_time: 600
      db_names: [shop_biz_03]
```

Add the address of the new instance to `.env`. It looks like `DB_CLUSTER1_DSN`, with the host, port and password of the new instance:

```bash
DB_CLUSTER2_DSN=root:drugox@tcp(10.0.0.2:3306)/?parseTime=true&loc=UTC&charset=utf8mb4
```

- A database name must be unique across all connections: the registration and the record of a shop hold only the name, and the program finds the instance by it. With a duplicate the application refuses to start and reports `duplicate database "shop_biz_01" (already in cluster_1)`.
- Leave `cluster_1` and the names in it alone: the existing shops are still there.
- Then, as before: `make init`, restart, and register `shop_biz_03`.

## Why registering comes last

Once a database is registered, a new shop may be put there at any moment. A process that has not been restarted by then does not know the database, and requests of that shop return 500. When you run several instances, restart all of them before you register it.

The database of a shop is decided at sign-up and does not change; the project has no tool to move a shop to another one either. So add a new database and close the old one while it is filling up, not when it is full.

Next: [9. Go live](09-ship.en.md)
