# 2. 商家注册

简体中文 | [English](02-register.en.md)

这一章注册三家商家：A、B 放在同一个业务库，C 放在另一个。

## 先登记业务库

`make init` 只是在业务库里建好了表。哪些库可以放新商家，要另外登记。在终端二执行：

```bash
go run ./cmd/app tenants database add shop_biz_01 --accept-new-tenant
go run ./cmd/app tenants database add shop_biz_02
```

第二条没有写 `--accept-new-tenant`，只登记，先不收新商家。注册时会从收新商家的库里随机挑一个；现在只开着一个，就知道 A、B 会分到哪里。一个都没开时，注册返回 503。

## 注册 A 和 B

给 A 的手机号发验证码，`purpose` 是用途，1 是注册：

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000001","purpose":1}'
```

项目还没有接短信服务，验证码打在终端一的日志里，是 `code=` 后面的 6 位数字：

```text
... msg="verification code" channel=verification contact_type=1 contact=13800000001 purpose=1 code=123456 ...
```

把下面的 `123456` 换成日志里的再执行：

```bash
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000001","code":"123456","tenant_name":"商家 A","password":"password-of-a"}'
# {"tenant_code":"GS000001"}
```

`tenant_code` 是商家的编号，登录时要填。B 也这样注册，同样换上日志里的验证码：

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000002","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000002","code":"123456","tenant_name":"商家 B","password":"password-of-b"}'
# {"tenant_code":"GS000002"}
```

请求里还可以带 `name`，是注册人的姓名，不带时用手机号。注册人是这家的管理员，员工怎么建见[第 7 章](07-employees.md)。

验证码 10 分钟内有效，填错 5 次作废；同一个手机号 60 秒才能再发一次。一个手机号只能注册一家，再注册返回 409。

## 注册 C，放到另一个库

关上 `shop_biz_01`，打开 `shop_biz_02`。马上生效，不用重启，A、B 不受影响：

```bash
go run ./cmd/app tenants database close shop_biz_01
go run ./cmd/app tenants database open shop_biz_02
```

再注册 C：

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000003","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000003","code":"123456","tenant_name":"商家 C","password":"password-of-c"}'
# {"tenant_code":"GS000003"}
```

看每个库放了几家：

```bash
go run ./cmd/app tenants database list
# "name": "shop_biz_01",
# "accept_new_tenant": false,
# "tenant_count": 2
# "name": "shop_biz_02",
# "accept_new_tenant": true,
# "tenant_count": 1
```

哪一家在哪个库，记在公共库的表 `tenant` 里。有 `sqlite3` 命令时可以直接看：

```bash
sqlite3 -header -column runtime/app.db "SELECT tenant_id, tenant_code, name, db_name FROM tenant"
# tenant_id  tenant_code  name    db_name
# 1          GS000001     商家 A  shop_biz_01
# 2          GS000002     商家 B  shop_biz_01
# 3          GS000003     商家 C  shop_biz_02
```

## 注册时做了什么

`internal/module/tenants/service/register.go` 里的 `register` 调用 `idb.Public.Transaction`，在公共库的同一个事务里完成以下步骤。

1. 用掉验证码；
2. 从收新商家的业务库里随机挑一个；
3. 查手机号有没有注册过，领一个编号，如 `GS000001`；
4. 建租户，把挑中的库名写进 `db_name`；
5. 建第一个账号，登录名就是手机号；
6. 建系统角色“管理员”分给这个账号，再建注册人的员工资料。

哪一步失败，都整个撤销，验证码也没有用掉，可以接着用。注册时不碰业务库，所以一个事务就够了。

下一章：[3. 登录](03-login.md)
