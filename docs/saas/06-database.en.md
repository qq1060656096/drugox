# 6. Add a business database

[简体中文](06-database.md) | English

More and more shops sign up, and the two business databases are filling up. In this chapter you add a third one, and new shops go there. Not a line of business code changes.

**The order matters**: let the program know the new database first, and let new shops in last.

## Let the program know the new database

Under `database.business` in `config/config.yaml`, add a connection modelled on `shop_biz_02`:

```yaml
    shop_biz_03:
      driver: sqlite
      dsn: "runtime/shop_biz_03.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
      max_open_conns: 1
```

Create the tables in terminal 2. The new database gets the tables of both goods and customers, and the existing ones are not affected:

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

D can use goods and customers at once, and the data of A is still in its own database:

```bash
D=$(signin GS000004 13800000004 password-of-d | field access_token)
curl -s localhost:8080/customers -H "Authorization: Bearer $D" --json '{"name":"Bob"}'
# {"id":1,"name":"Bob",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"Alice",...}],"total":1,"page":1,"size":20}
```

## Why registering comes last

Once a database is registered, a new shop may be put there at any moment. A process that has not been restarted by then does not know the database, and requests of that shop return 500. When you run several instances, restart all of them before you register it.

The database of a shop is decided at sign-up and does not change; the project has no tool to move a shop to another one either. So add a new database and close the old one while it is filling up, not when it is full.

Next: [7. Go live](07-ship.en.md)
