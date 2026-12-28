# 8. 加一个业务库

简体中文 | [English](08-database.en.md)

商家越来越多，现有的两个业务库快放不下了。这一章加第三个，让新注册的商家分到那里。业务代码一行不用改。

**顺序不能换**：先让程序认识新库，最后才让新商家进来。

## 选一种加法

每个业务库在 `business` 分组里有唯一的名字和自己的连接池。多家商家可以共用一个业务库，新增一家商家不需要为它新建连接池。

本章用 SQLite，一个库对应一个文件，下面直接加连接。MySQL 还可以给已建好表的库指定一个来源连接，见[用 MySQL 时怎么写](#用-mysql-时怎么写)。

## 让程序认识新库

`config/config.yaml` 的 `database.business` 下，照着 `shop_biz_02` 加一个连接：

```yaml
    shop_biz_03:
      driver: sqlite
      dsn: "runtime/shop_biz_03.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
      max_open_conns: 1
```

在终端二执行迁移。新业务库会建好商品表、客户表和发号表 `sequence`。业务编号要在保存记录的同一个业务库事务里领取，写入失败时让计数一起回滚。租户编号和账号编号仍在公共库领取。

```bash
make init
```

在终端一重启服务。

## 让新商家进来

先让 `shop_biz_02` 停止接收新租户，再登记新库。原有商家继续读写 `shop_biz_02`。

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

D 马上可以用商品。客户现在是收费应用，要平台给它开通。开通以后 D 的客户记在新库里，A 的数据还在原来的库里：

```bash
go run ./cmd/app apps grant GS000004 customer
D=$(signin GS000004 13800000004 password-of-d | field access_token)
curl -s localhost:8080/customers -H "Authorization: Bearer $D" --json '{"name":"李小红"}'
# {"id":1,"name":"李小红",...}
curl -s localhost:8080/customers -H "Authorization: Bearer $A"
# {"items":[{"id":1,"name":"王小明",...}],"total":1,"page":1,"size":20}
```

## 用 MySQL 时怎么写

[第 9 章](09-ship.md)会换成 MySQL。先在目标实例上建好 `shop_biz_03`，再在 `database.business` 下加一个连接。

```yaml
    shop_biz_03:
      driver: mysql
      dsn: "${DB_BUSINESS3_DSN}"
      max_open_conns: 25
```

`.env` 中的连接串要带上库名。使用别的实例时，换成对应的地址和账号。

```dotenv
DB_BUSINESS3_DSN=root:drugox@tcp(127.0.0.1:13306)/shop_biz_03?parseTime=true&loc=UTC&charset=utf8mb4
```

先执行 `make init` 建表。接着从直连和派生两种方式里选一种，`shop_biz_03` 只登记一次。

**直连**时，所有服务实例保留上面的配置，重启后执行 `go run ./cmd/app tenants database add shop_biz_03 --accept-new-tenant`。选择派生方式时跳过这条命令。

**从已有连接派生**适用于已建好表的业务库。迁移配置中保留直连，服务配置中把新增的直连换成 `database.cluster` 下的来源连接。同名直连优先。来源连接的账号要能访问新库。

```yaml
  cluster:
    cluster_1:
      driver: mysql
      dsn: "${DB_BUSINESS1_DSN}"
      max_open_conns: 25
```

所有实例重启后，改用下面的命令登记一次。

```bash
go run ./cmd/app tenants database add shop_biz_03 --connection cluster_1 --accept-new-tenant
```

登记表的 `business_database.connection_name` 保存 `cluster_1`。每个进程首次访问时用 `WithDatabase` 派生连接串，用 `AddConn` 注册连接池。登记不会建库或建表，独立的迁移进程需要自己的目标库配置。

## 为什么最后才登记

登记以后，新商家随时会分到新库。这时还有没重启的进程，它就不认识这个库，这家的请求会返回 500。开了几个实例时，要全部重启完再登记。

商家分到哪个库，注册时就定了，以后不会变；项目也不带把商家搬到别的库的工具。所以快满时就加新库、关老库，不要等到放不下。

下一章：[9. 上线](09-ship.md)
