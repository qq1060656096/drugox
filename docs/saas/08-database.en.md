# 8. Add a business database

[简体中文](08-database.md) | English

More and more shops sign up, and the two business databases are filling up. In this chapter you add a third one, and new shops go there. Not a line of business code changes.

**The order matters**: let the program know the new database first, and let new shops in last.

## Register and migrate

Leave the service from chapter 7 running. In terminal 2 register the database without accepting new tenants, then run its migrations. SQLite creates `runtime/shop_biz_03.db` alongside the default business database.

```bash
go run ./cmd/app tenants database add shop_biz_03
go run ./cmd/app migrate up --group business --conn shop_biz_03
```

Migration creates the goods, customers and sequence tables. A full `make init` also reads the registry, including databases closed to new tenants.

## Let new shops in

After migration succeeds, open the new database, then close the old one. Existing shops keep their original database.

```bash
go run ./cmd/app tenants database open shop_biz_03
go run ./cmd/app tenants database close shop_biz_02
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

The MySQL project in [chapter 9](09-ship.en.md) uses `DB_DSN` for the shared database and `DB_BUSINESS_DSN` for the default business database. The example in `.env` uses `root:drugox@tcp(127.0.0.1:13306)/shop_biz_01?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s` for the latter. Additional databases inherit its credentials and driver options. On the target server run `CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4` and grant that account access. Use a unique database name across hosts. Replace the address below with one reachable from all instances.

```bash
go run ./cmd/app tenants database add shop_biz_03 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business --conn shop_biz_03
go run ./cmd/app tenants database open shop_biz_03
```

The shared table `business_database` stores the name, host and port. Startup and migrations can connect to the default database using its configured address even when the registry is empty. Once registered, startup, migrations and requests use the registered address. If that address is unreachable, the application never falls back to the old address. At startup, the service logs a warning and retries on access. It opens other pools on first access. Requests always use their own tenant’s database. Restrict writes to the registry to trusted operators. Adding a new host requires no configuration change or restart.

## Changing the address of an existing business database

Check that the new address serves the same logical database and that the configured credentials work there. Switching endpoints does not copy data. If the instances have independent storage, arrange replication first, including writes committed by in-flight requests after the switch.

Run this MySQL statement on the shared database. Keep the name and update the host and port together.

```sql
UPDATE business_database
SET host = 'db4.example.com', port = 3307, updated_at = UTC_TIMESTAMP(6)
WHERE name = 'shop_biz_03';
```

After commit, each service process picks up the new address on its next lookup without restarting. If a concurrent request switches the named pool to a different address during a lookup, the service reads the registry again. Requests and transactions that already selected the database finish on the old pool. It closes after the last user releases it. If the new pool fails to open, the request fails and later requests retry. Writes never fall back to the previous address. Keep the old endpoint available until every instance has switched, in-flight requests have finished and replication has caught up.

Next: [9. Go live](09-ship.en.md)
