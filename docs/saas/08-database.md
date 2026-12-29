# 8. 加一个业务库

简体中文 | [English](08-database.en.md)

商家越来越多，现有的两个业务库快放不下了。这一章加第三个，让新注册的商家分到那里。业务代码一行不用改。

**顺序不能换**：先让程序认识新库，最后才让新商家进来。

## 登记和建表

保持第 7 章的服务运行。在终端二先登记新库，暂时不收新商家，再单独给它执行迁移。SQLite 在默认业务库所在目录按库名创建 `runtime/shop_biz_03.db`。

```bash
go run ./cmd/app tenants database add shop_biz_03
go run ./cmd/app migrate up --group business --conn shop_biz_03
```

迁移会建立商品表、客户表和发号表 `sequence`。以后执行 `make init` 也会读取登记表，给所有已登记的库执行迁移，包括不再接收新租户的库。

## 让新商家进来

迁移成功后先打开新库，再关上老库。已有商家仍在原库。

```bash
go run ./cmd/app tenants database open shop_biz_03
go run ./cmd/app tenants database close shop_biz_02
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

[第 9 章](09-ship.md) 的 MySQL 项目在 `.env` 中用 `DB_DSN` 连接公共库，用 `DB_BUSINESS_DSN` 连接默认业务库。后者的示例是 `root:drugox@tcp(127.0.0.1:13306)/shop_biz_01?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s`。新增业务库沿用这个连接串的凭据和驱动选项，要用别的账号见[给业务库配单独的账号](#给业务库配单独的账号)。先在目标实例执行 `CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4`，并给这个账号授权。不同主机的库名也要唯一。把示例地址换成所有服务实例都能访问的主机和端口。

```bash
go run ./cmd/app tenants database add shop_biz_03 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business --conn shop_biz_03
go run ./cmd/app tenants database open shop_biz_03
```

公共库的 `business_database` 保存库名、主机和端口。只有可信运维人员才能修改登记信息。即使登记表为空，启动和迁移也能按配置连接默认业务库。登记同名库后，启动、迁移和请求都使用登记地址，连接失败时不会回退到旧地址。服务启动时若连不上默认库，会记录警告，下次访问该库时重试。其他业务库首次访问时再连接。请求始终按租户选库。新增主机无需改配置或重启。多一个库就多一个连接池，加之前先看[连接数](#连接数怎么算)够不够。

## 连接数怎么算

每个进程给公共库开一个连接池，访问过的业务库再各开一个。池里的连接空闲 10 分钟才关，所以数据库的上限要容得下全部的池：

```text
进程数 ×（公共库的池 + 业务库个数 × 每个业务库的池）
```

公共库的池默认是 50，业务库的是 25。开两个 `serve`、用两个业务库就是 2 ×（50 + 2 × 25）= 200，超过了 MySQL 默认的上限。忙起来会有请求返回 500，日志里是 `Error 1040: Too many connections`，`/readyz` 却可能还是 200。

| 数据库 | 默认上限 | 怎么查现在的上限 |
| --- | --- | --- |
| MySQL | 151 | `SHOW VARIABLES LIKE 'max_connections'` |
| PostgreSQL | 100，其中 3 个留给超级用户 | `SHOW max_connections` |
| SQL Server | 32767 | `SELECT @@MAX_CONNECTIONS` |

超过时把池改小，或者调大数据库的上限。上面的例子把 `config/config.yaml` 里两个池都改成 20，重启后是 2 ×（20 + 2 × 20）= 120。池用完时请求排队等连接，不会报错。

```yaml
database:
  default:
    default:
      # driver、dsn 不变
      max_idle_conns: 20
      max_open_conns: 20
  business:
    default:
      # driver、dsn 不变，没有单独配置的业务库都用这里的池参数
      max_idle_conns: 20
      max_open_conns: 20
```

加业务库、加实例前都算一遍，还要算上这些：

- 消费者也是一个进程。用数据库队列时，每个进程再加队列库的池，默认 20。
- 滚动更新时新旧进程同时在跑；换业务库的地址时，旧池要等请求结束才关。
- 迁移和运维命令也要连接，留出几个。
- 业务库分在几个数据库实例上时，每个实例只算自己有的库。

## 更换已有业务库的地址

先确认新地址指向同一个逻辑库，配置的业务账号有权访问。切换只改变连接去向，不会复制数据。若新旧实例独立存储，先安排数据同步，确保旧请求在切换后提交的写入也能同步过去。

在公共库执行下面的 MySQL 语句。库名保持不变，主机与端口一起更新。

```sql
UPDATE business_database
SET host = 'db4.example.com', port = 3307, updated_at = UTC_TIMESTAMP(6)
WHERE name = 'shop_biz_03';
```

提交后，各服务进程在下一次选库时使用新地址，无需重启。并发选库时，如果查询期间同名池已换到另一个地址，服务会重新查表确认。已选库的请求和事务继续使用旧池，最后一个请求结束后旧池关闭。新池打开失败时本次请求报错，后续请求会重试，不会回到旧地址写入。确认所有实例都已切换、旧请求都已结束且数据同步完成后，再下线旧地址。

## 给业务库配单独的账号

所有业务库默认共用 `DB_BUSINESS_DSN` 里的账号。想让一个账号只能访问一个库时，把这个库单独写进配置。下面在 MySQL 上加业务库 `shop_biz_05`。

先建库和账号。执行迁移也用这个账号，所以要能建表：

```sql
CREATE DATABASE shop_biz_05 CHARACTER SET utf8mb4;
CREATE USER 'shop_biz_05'@'%' IDENTIFIED BY '<密码>';
GRANT ALL ON shop_biz_05.* TO 'shop_biz_05'@'%';
```

在 `.env` 加上它的连接串，`.env.example` 也加一行示例，缺了 `make test` 会失败：

```bash
DB_SHOP_BIZ_05_DSN=shop_biz_05:<密码>@tcp(127.0.0.1:13306)/shop_biz_05?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s
```

在 `config/config.yaml` 的 `database.business` 下加一项，名字就是库名：

```yaml
database:
  business:
    default:
      # 不变
    shop_biz_05:
      driver: mysql
      dsn: "${DB_SHOP_BIZ_05_DSN}"
      max_idle_conns: 25          # 连接池参数不沿用 default 的，要写全
      max_open_conns: 25
      conn_max_lifetime: 3600
      conn_max_idle_time: 600
```

重启所有实例，再登记。**登记时不带 `--host` 和 `--port`**：

```bash
go run ./cmd/app tenants database add shop_biz_05
go run ./cmd/app migrate up --group business --conn shop_biz_05
go run ./cmd/app tenants database open shop_biz_05
```

这样配有几个限制：

- **登记里有地址时，配置里的这一项不起作用**，也没有提示：程序连登记的地址，用 `DB_BUSINESS_DSN` 的账号。库已经带着地址登记过时，先让所有实例用上新配置，再在公共库执行 `UPDATE business_database SET host = NULL, port = NULL WHERE name = 'shop_biz_05'`。
- **换地址要改配置，再重启所有实例**，不能像上一节那样只改登记表。
- **启动时就会连接它**。它连不上时，`serve` 和 `tenants` 这些命令都启动不了；运行中连不上时，`/readyz` 返回 503，按它摘流量的话，别家也会受影响。没写进配置的业务库用到时才连接，出问题只影响自己库里的商家。
- **默认业务库不能这样配**。它的账号就是 `DB_BUSINESS_DSN` 里的那个，登记时必须带地址；把它的库名再写进配置，启动时报 `duplicate business connection`。

## 把一家商家搬到另一个业务库

一家商家的数据太多，想让它换一个库时，现在没有命令，要照这一节手工搬。先看清楚限制：

- **搬的时候这家用不了**。没有只读状态，停用以后连查询都返回 403，也登录不了。别家不受影响。
- **只能搬进编号不冲突的库**。每个业务库的商品、客户都从 1 开始编号，两个库都有数据时几乎一定会重复，复制时报 `Duplicate entry '1' for key 'goods.PRIMARY'`。最稳的是搬进一个刚建好、还没开放注册的库。几家要搬到一起时一次搬完：先搬的那家有了新数据，后搬的就会冲突。
- **后台任务和消费者不看商家有没有停用**。它们会改这家的数据时，搬之前先停掉。

下面在 MySQL 上把商家 A 从 `shop_biz_01` 搬到新建的 `shop_biz_04`。动手前先备份。

1. 照[用 MySQL 时怎么写](#用-mysql-时怎么写)建库、授权，登记后执行迁移，先不要 `open`：

   ```bash
   go run ./cmd/app tenants database add shop_biz_04 --host 127.0.0.1 --port 13306
   go run ./cmd/app migrate up --group business --conn shop_biz_04
   ```

2. 在公共库停用这家，再等已经进来的请求处理完：

   ```sql
   SELECT tenant_id, db_name FROM tenant WHERE tenant_code = 'GS000001';  -- 1，shop_biz_01
   UPDATE tenant SET status = 2, updated_at = UTC_TIMESTAMP(6) WHERE tenant_id = 1;
   ```

3. 复制这家的行，编号不变。业务库里有 `tenant_id` 列的表都要复制，发号表 `sequence` 也要，自己加的表不要漏：

   ```sql
   SELECT table_name FROM information_schema.columns WHERE table_schema = 'shop_biz_01' AND column_name = 'tenant_id';
   INSERT INTO shop_biz_04.goods     SELECT * FROM shop_biz_01.goods     WHERE tenant_id = 1;
   INSERT INTO shop_biz_04.customers SELECT * FROM shop_biz_01.customers WHERE tenant_id = 1;
   INSERT INTO shop_biz_04.sequence  SELECT * FROM shop_biz_01.sequence  WHERE tenant_id = 1;
   ```

   两个库不在同一个实例上时，用 `mysqldump` 导出，再导入目标库：

   ```bash
   mysqldump -h <旧主机> -u <账号> -p --single-transaction --set-gtid-purged=OFF --no-tablespaces --no-create-info \
     --where="tenant_id = 1" shop_biz_01 goods customers sequence > tenant1.sql
   mysql -h <新主机> -u <账号> -p shop_biz_04 < tenant1.sql
   ```

   中途出错时，先把目标库里 `tenant_id = 1` 的行删掉，再重新复制。

4. 核对。每张表在两个库里各查一遍，行数和最后修改时间都要一样：

   ```sql
   SELECT COUNT(*), MAX(updated_at) FROM shop_biz_01.goods WHERE tenant_id = 1;
   SELECT COUNT(*), MAX(updated_at) FROM shop_biz_04.goods WHERE tenant_id = 1;
   ```

5. 在公共库改成新库，同时启用：

   ```sql
   UPDATE tenant SET db_name = 'shop_biz_04', status = 1, updated_at = UTC_TIMESTAMP(6) WHERE tenant_id = 1;
   ```

   各个实例从下一次请求起用新库，不用重启。停用前发出的 token 没过期的还能用。

6. 登录这家，查一遍商品和客户，再新建一条。都正常以后，删掉旧库里这家的行：

   ```sql
   DELETE FROM shop_biz_01.goods     WHERE tenant_id = 1;
   DELETE FROM shop_biz_01.customers WHERE tenant_id = 1;
   DELETE FROM shop_biz_01.sequence  WHERE tenant_id = 1;
   ```

第 5 步之前发现不对，把 `status` 改回 1 就回到原来的样子，旧库的数据没动过。第 5 步之后新数据已经写进新库，不能只把 `db_name` 改回去。

别的数据库步骤一样，SQL 照各自的语法写。带着编号复制时，PostgreSQL 要另外调整自增序号，SQL Server 要先允许写编号，见[换数据库时怎么导数据](../grow/05-scale.md#用到真实的项目上)。

下一章：[9. 上线](09-ship.md)
