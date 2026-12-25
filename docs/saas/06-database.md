# 6. 加一个业务库

简体中文 | [English](06-database.en.md)

商家越来越多，现有的两个业务库快放不下了。这一章加第三个，让新注册的商家分到那里。业务代码一行不用改。

**顺序不能换**：先让程序认识新库，最后才让新商家进来。

## 让程序认识新库

`config/config.yaml` 的 `database.business` 下，照着 `shop_biz_02` 加一个连接：

```yaml
    shop_biz_03:
      driver: sqlite
      dsn: "runtime/shop_biz_03.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
      max_open_conns: 1
```

在终端二建表。新库里商品和客户的表都会建好，已有的库不受影响：

```bash
make init
```

在终端一重启服务。

## 让新商家进来

关上 `shop_biz_02`，登记新库：

```bash
go run ./cmd/app tenants database close shop_biz_02
go run ./cmd/app tenants database add shop_biz_03 --accept-new-tenant
```

注册商家 D，同样换上终端一日志里的验证码：

```bash
curl -s localhost:8080/public/sms/send-code --json '{"mobile":"13800000004","purpose":1}'
curl -s localhost:8080/public/tenant/register --json '{"mobile":"13800000004","code":"123456","tenant_name":"商家 D","password":"password-of-d"}'
# {"tenant_code":"GS000004"}
go run ./cmd/app tenants database list
# "name": "shop_biz_03",
# "tenant_count": 1
```

D 可以马上用商品和客户，A 的数据还在原来的库里：

```bash
D=$(signin GS000004 13800000004 password-of-d | field access_token)
curl -s localhost:8080/customers -H "Authorization: Bearer $D" --json '{"name":"李小红"}'
# {"id":1,"name":"李小红",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"王小明",...}],"total":1,"page":1,"size":20}
```

## 为什么最后才登记

登记以后，新商家随时会分到新库。这时还有没重启的进程，它就不认识这个库，这家的请求会返回 500。开了几个实例时，要全部重启完再登记。

商家分到哪个库，注册时就定了，以后不会变；项目也不带把商家搬到别的库的工具。所以快满时就加新库、关老库，不要等到放不下。

下一章：[7. 上线](07-ship.md)
