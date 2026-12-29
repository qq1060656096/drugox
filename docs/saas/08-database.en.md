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

The MySQL project in [chapter 9](09-ship.en.md) uses `DB_DSN` for the shared database and `DB_BUSINESS_DSN` for the default business database. The example in `.env` uses `root:drugox@tcp(127.0.0.1:13306)/shop_biz_01?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s` for the latter. Additional databases inherit its credentials and driver options; to use another account, see [a separate account for a business database](#a-separate-account-for-a-business-database). On the target server run `CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4` and grant that account access. Use a unique database name across hosts. Replace the address below with one reachable from all instances.

```bash
go run ./cmd/app tenants database add shop_biz_03 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business --conn shop_biz_03
go run ./cmd/app tenants database open shop_biz_03
```

The shared table `business_database` stores the name, host and port. Startup and migrations can connect to the default database using its configured address even when the registry is empty. Once registered, startup, migrations and requests use the registered address. If that address is unreachable, the application never falls back to the old address. At startup, the service logs a warning and retries on access. It opens other pools on first access. Requests always use their own tenant’s database. Restrict writes to the registry to trusted operators. Adding a new host requires no configuration change or restart. Every database adds a connection pool, so check [how many connections you need](#how-many-connections-you-need) first.

## How many connections you need

Each process opens one connection pool for the shared database and one for every business database it has used. A pooled connection is closed only after 10 idle minutes, so the database limit has to hold all the pools:

```text
processes x (shared pool + number of business databases x pool of one business database)
```

The shared pool is 50 by default and a business pool is 25. Two `serve` processes with two business databases make 2 x (50 + 2 x 25) = 200, more than MySQL allows by default. Under load some requests return 500 and the log shows `Error 1040: Too many connections`, while `/readyz` may still return 200.

| Database | Default limit | Show the current limit |
| --- | --- | --- |
| MySQL | 151 | `SHOW VARIABLES LIKE 'max_connections'` |
| PostgreSQL | 100, 3 of them reserved for superusers | `SHOW max_connections` |
| SQL Server | 32767 | `SELECT @@MAX_CONNECTIONS` |

If you go over it, make the pools smaller or raise the limit of the database. For the example above, set both pools in `config/config.yaml` to 20 and restart: 2 x (20 + 2 x 20) = 120. When a pool is used up, requests wait for a connection instead of failing.

```yaml
database:
  default:
    default:
      # driver and dsn stay the same
      max_idle_conns: 20
      max_open_conns: 20
  business:
    default:
      # driver and dsn stay the same, used by every business database without its own entry
      max_idle_conns: 20
      max_open_conns: 20
```

Do the sum again before you add a business database or an instance, and count these too:

- A consumer is a process as well. With the database queue, add the pool of the queue database to every process, 20 by default.
- During a rolling update old and new processes run together, and after a business database changes its address the old pool stays until its requests finish.
- Migrations and operations commands need connections too, so leave a few.
- If the business databases are on several database instances, count only the ones on that instance.

## Changing the address of an existing business database

Check that the new address serves the same logical database and that the configured credentials work there. Switching endpoints does not copy data. If the instances have independent storage, arrange replication first, including writes committed by in-flight requests after the switch.

Run this MySQL statement on the shared database. Keep the name and update the host and port together.

```sql
UPDATE business_database
SET host = 'db4.example.com', port = 3307, updated_at = UTC_TIMESTAMP(6)
WHERE name = 'shop_biz_03';
```

After commit, each service process picks up the new address on its next lookup without restarting. If a concurrent request switches the named pool to a different address during a lookup, the service reads the registry again. Requests and transactions that already selected the database finish on the old pool. It closes after the last user releases it. If the new pool fails to open, the request fails and later requests retry. Writes never fall back to the previous address. Keep the old endpoint available until every instance has switched, in-flight requests have finished and replication has caught up.

## A separate account for a business database

By default all business databases share the account in `DB_BUSINESS_DSN`. If an account should reach one database only, give that database its own entry in the configuration. The example adds the business database `shop_biz_05` on MySQL.

Create the database and the account first. Migrations run with this account too, so it must be able to create tables:

```sql
CREATE DATABASE shop_biz_05 CHARACTER SET utf8mb4;
CREATE USER 'shop_biz_05'@'%' IDENTIFIED BY '<password>';
GRANT ALL ON shop_biz_05.* TO 'shop_biz_05'@'%';
```

Add its connection string to `.env`, and an example line to `.env.example`, otherwise `make test` fails:

```bash
DB_SHOP_BIZ_05_DSN=shop_biz_05:<password>@tcp(127.0.0.1:13306)/shop_biz_05?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s
```

Add an entry under `database.business` in `config/config.yaml`, named after the database:

```yaml
database:
  business:
    default:
      # unchanged
    shop_biz_05:
      driver: mysql
      dsn: "${DB_SHOP_BIZ_05_DSN}"
      max_idle_conns: 25          # the pool settings of default do not apply here, write them all
      max_open_conns: 25
      conn_max_lifetime: 3600
      conn_max_idle_time: 600
```

Restart every instance, then register the database **without `--host` and `--port`**:

```bash
go run ./cmd/app tenants database add shop_biz_05
go run ./cmd/app migrate up --group business --conn shop_biz_05
go run ./cmd/app tenants database open shop_biz_05
```

This has some limits:

- **An address in the registry overrides the entry**, without a message: the application connects to the registered address with the account in `DB_BUSINESS_DSN`. If the database is already registered with an address, first roll out the new configuration to every instance, then run `UPDATE business_database SET host = NULL, port = NULL WHERE name = 'shop_biz_05'` in the shared database.
- **To change the address, change the configuration and restart every instance.** Updating the registry as in the previous section is not enough.
- **It is connected at startup.** If it is unreachable, `serve` and commands such as `tenants` do not start. If it goes down later, `/readyz` returns 503, and if that takes instances out of service, other shops are affected too. Business databases that are not in the configuration are connected on first use, and a failure only affects the shops in them.
- **The default business database cannot be set up this way.** Its account is the one in `DB_BUSINESS_DSN` and it has to be registered with an address. If you add an entry with its name, startup fails with `duplicate business connection`.

## Moving a shop to another business database

When one shop has too much data and should live in another database, there is no command for it yet, so you move it by hand as shown here. Know the limits first:

- **The shop cannot be used during the move.** There is no read-only status: once it is disabled, even reads return 403 and nobody can sign in. Other shops are not affected.
- **The target must not have the same IDs.** Goods and customers are numbered from 1 in every business database, so if both databases have data, some IDs almost certainly collide and the copy fails with `Duplicate entry '1' for key 'goods.PRIMARY'`. The safest target is a new database that is not open to registrations yet. To put several shops together, move them all at once: as soon as the first one has new data, the next one collides.
- **Background jobs and consumers do not check whether a shop is disabled.** If they change data of this shop, stop them before you start.

The example moves shop A from `shop_biz_01` to a new `shop_biz_04` on MySQL. Take a backup first.

1. Create the database and grant access as in [What to write with MySQL](#what-to-write-with-mysql), register it and run the migrations, but do not `open` it yet:

   ```bash
   go run ./cmd/app tenants database add shop_biz_04 --host 127.0.0.1 --port 13306
   go run ./cmd/app migrate up --group business --conn shop_biz_04
   ```

2. Disable the shop in the shared database, then wait for the requests already running to finish:

   ```sql
   SELECT tenant_id, db_name FROM tenant WHERE tenant_code = 'GS000001';  -- 1, shop_biz_01
   UPDATE tenant SET status = 2, updated_at = UTC_TIMESTAMP(6) WHERE tenant_id = 1;
   ```

3. Copy the rows of this shop and keep the IDs. Copy every table with a `tenant_id` column, including the `sequence` table and the tables you added yourself:

   ```sql
   SELECT table_name FROM information_schema.columns WHERE table_schema = 'shop_biz_01' AND column_name = 'tenant_id';
   INSERT INTO shop_biz_04.goods     SELECT * FROM shop_biz_01.goods     WHERE tenant_id = 1;
   INSERT INTO shop_biz_04.customers SELECT * FROM shop_biz_01.customers WHERE tenant_id = 1;
   INSERT INTO shop_biz_04.sequence  SELECT * FROM shop_biz_01.sequence  WHERE tenant_id = 1;
   ```

   If the databases are on different instances, export with `mysqldump` and import into the target:

   ```bash
   mysqldump -h <old host> -u <account> -p --single-transaction --set-gtid-purged=OFF --no-tablespaces --no-create-info \
     --where="tenant_id = 1" shop_biz_01 goods customers sequence > tenant1.sql
   mysql -h <new host> -u <account> -p shop_biz_04 < tenant1.sql
   ```

   If it fails halfway, delete the rows with `tenant_id = 1` from the target and copy again.

4. Compare. Query every table in both databases: the row count and the last update time have to be the same:

   ```sql
   SELECT COUNT(*), MAX(updated_at) FROM shop_biz_01.goods WHERE tenant_id = 1;
   SELECT COUNT(*), MAX(updated_at) FROM shop_biz_04.goods WHERE tenant_id = 1;
   ```

5. In the shared database, point the shop to the new database and enable it:

   ```sql
   UPDATE tenant SET db_name = 'shop_biz_04', status = 1, updated_at = UTC_TIMESTAMP(6) WHERE tenant_id = 1;
   ```

   Every instance uses the new database from the next request on, without a restart. Tokens issued before the shop was disabled still work until they expire.

6. Sign in to the shop, list its goods and customers and create a new one. When all of it works, delete the rows of this shop from the old database:

   ```sql
   DELETE FROM shop_biz_01.goods     WHERE tenant_id = 1;
   DELETE FROM shop_biz_01.customers WHERE tenant_id = 1;
   DELETE FROM shop_biz_01.sequence  WHERE tenant_id = 1;
   ```

If something looks wrong before step 5, set `status` back to 1 and everything is as it was: the old database has not been changed. After step 5 new data is already in the new database, so changing `db_name` back is not enough.

The steps are the same on other databases, with the SQL written for that database. When rows are copied with their IDs, PostgreSQL needs its sequences reset and SQL Server has to be told to accept IDs, see [copying data when you change the database](../grow/05-scale.en.md#do-it-in-a-real-project).

Next: [9. Go live](09-ship.en.md)
