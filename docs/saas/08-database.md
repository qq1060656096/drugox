# 8. 加一个业务库

简体中文 | [English](08-database.en.md)

商家越来越多，现有的两个业务库快放不下了。这一章加第三个，让新注册的商家分到那里。业务代码一行不用改。

**顺序不能换**：先让程序认识新库，最后才让新商家进来。

## 选一种加法

新库写进配置有两种写法：

| | 加一个连接 | 在已有连接的 `db_names` 里加库名 |
| --- | --- | --- |
| 新库在哪 | 单独的 SQLite 文件，或者另一个数据库实例 | 和现有的业务库在同一个实例上 |
| 连接池 | 新连接自己一个 | 和这个实例上的业务库共用 |
| 什么时候用 | 用 SQLite；或者实例的 CPU、磁盘、连接数不够了 | 单个库太大，实例还有余量 |

这一章的项目用 SQLite，一个库就是一个文件，只能加连接，下面照这种做。换成 MySQL 以后通常先加 `db_names`，实例撑不住了再加连接，写法见[用 MySQL 时怎么写](#用-mysql-时怎么写)。两种只有这一步不同，后面的建表、重启、登记都一样。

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

[第 9 章](09-ship.md)会换成 MySQL。那时现有的业务库都在一个实例上，是配置里的连接 `cluster_1`。

**同一个实例上加库**：先在这个实例上建库，再把名字加进 `db_names`：

```sql
CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4;
```

```yaml
      db_names: [shop_biz_01, shop_biz_02, shop_biz_03]
```

**加一个实例**：在新的实例上建库，再在 `database.business` 下照着 `cluster_1` 加一个连接 `cluster_2`，里面只写新实例上的库：

```yaml
    cluster_2:
      driver: mysql
      dsn: "${DB_CLUSTER2_DSN}" # 不带库名，值在 .env 里
      max_idle_conns: 50
      max_open_conns: 50
      conn_max_lifetime: 3600
      conn_max_idle_time: 600
      db_names: [shop_biz_03]
```

`.env` 里加上新实例的地址，写法和 `DB_CLUSTER1_DSN` 一样，换成新实例的主机、端口和密码：

```bash
DB_CLUSTER2_DSN=root:drugox@tcp(10.0.0.2:3306)/?parseTime=true&loc=UTC&charset=utf8mb4
```

- 库名在所有连接里不能重复：登记和商家的记录里只有库名，程序靠它找到是哪个实例。重复时应用不肯启动，报 `duplicate database "shop_biz_01" (already in cluster_1)`。
- `cluster_1` 和里面的库名不要动，老商家还在那里。
- 之后一样是 `make init`、重启、登记 `shop_biz_03`。

## 为什么最后才登记

登记以后，新商家随时会分到新库。这时还有没重启的进程，它就不认识这个库，这家的请求会返回 500。开了几个实例时，要全部重启完再登记。

商家分到哪个库，注册时就定了，以后不会变；项目也不带把商家搬到别的库的工具。所以快满时就加新库、关老库，不要等到放不下。

下一章：[9. 上线](09-ship.md)
