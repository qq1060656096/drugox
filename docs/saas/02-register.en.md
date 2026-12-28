# 2. Shops sign up

[简体中文](02-register.md) | English

In this chapter three shops sign up: A and B go to the same business database, and C to the other.

## Register the business databases first

`make init` only created the tables in the business databases. Which of them take new shops is registered separately. In terminal 2:

```bash
go run ./cmd/app tenants database add shop_biz_01 --accept-new-tenant
go run ./cmd/app tenants database add shop_biz_02
```

The second command has no `--accept-new-tenant`: the database is registered but does not take new shops yet. Sign-up picks one of the databases that take new shops at random; with only one of them open, you know where A and B will go. When none is open, sign-up returns 503.

## Sign up A and B

Send a verification code to the mobile number of A. `purpose` says what the code is for, and 1 is sign-up:

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000001","purpose":1}'
```

The project is not connected to an SMS service yet, so the code goes to the log in terminal 1: it is the 6 digits after `code=`:

```text
... msg="verification code" channel=verification contact_type=1 contact=13800000001 purpose=1 code=123456 ...
```

Replace `123456` below with the code in the log, then run it:

```bash
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000001","code":"123456","tenant_name":"Shop A","password":"password-of-a"}'
# {"tenant_code":"GS000001"}
```

`tenant_code` is the code of the shop, which you need to log in. Sign up B the same way, again with the code from the log:

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000002","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000002","code":"123456","tenant_name":"Shop B","password":"password-of-b"}'
# {"tenant_code":"GS000002"}
```

The request can also carry `name`, the name of whoever signs up; without it the mobile number is used. Whoever signs up is the administrator of the shop, and [chapter 7](07-employees.en.md) shows how to create employees.

A code is valid for 10 minutes, and five wrong attempts make it void; a mobile number can get a new one only every 60 seconds. A mobile number can sign up one shop, and a second attempt returns 409.

## Sign up C, in the other database

Close `shop_biz_01` and open `shop_biz_02`. This takes effect at once, without a restart, and does not affect A and B:

```bash
go run ./cmd/app tenants database close shop_biz_01
go run ./cmd/app tenants database open shop_biz_02
```

Now sign up C:

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000003","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000003","code":"123456","tenant_name":"Shop C","password":"password-of-c"}'
# {"tenant_code":"GS000003"}
```

See how many shops each database holds:

```bash
go run ./cmd/app tenants database list
# "name": "shop_biz_01",
# "accept_new_tenant": false,
# "tenant_count": 2
# "name": "shop_biz_02",
# "accept_new_tenant": true,
# "tenant_count": 1
```

Which shop is in which database is stored in the table `tenant` of the shared database. If you have the `sqlite3` command, you can look at it:

```bash
sqlite3 -header -column runtime/app.db "SELECT tenant_id, tenant_code, name, db_name FROM tenant"
# tenant_id  tenant_code  name    db_name
# 1          GS000001     Shop A  shop_biz_01
# 2          GS000002     Shop B  shop_biz_01
# 3          GS000003     Shop C  shop_biz_02
```

## What happens at sign-up

In `internal/module/tenants/service/register.go`, `register` calls `idb.Public.Transaction` to run these steps in one transaction on the shared database.

1. uses up the verification code;
2. picks one of the business databases that take new shops at random;
3. checks that the mobile number has not signed up yet, and takes a code such as `GS000001`;
4. creates the tenant, with the name of the picked database in `db_name`;
5. creates the first account, whose login name is the mobile number;
6. creates the system role "administrator", gives it to that account, and creates the employee record of whoever signed up.

If any step fails, everything is undone; the verification code has not been used up either and still works. Sign-up does not touch the business databases, so one transaction is enough.

Next: [3. Log in](03-login.en.md)
