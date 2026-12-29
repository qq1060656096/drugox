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

[第 9 章](09-ship.md) 的 MySQL 项目在 `.env` 中用 `DB_DSN` 连接公共库，用 `DB_BUSINESS_DSN` 连接默认业务库。后者的示例是 `root:drugox@tcp(127.0.0.1:13306)/shop_biz_01?parseTime=true&loc=UTC&charset=utf8mb4&timeout=5s`。新增业务库沿用这个连接串的凭据和驱动选项。先在目标实例执行 `CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4`，并给这个账号授权。不同主机的库名也要唯一。把示例地址换成所有服务实例都能访问的主机和端口。

```bash
go run ./cmd/app tenants database add shop_biz_03 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business --conn shop_biz_03
go run ./cmd/app tenants database open shop_biz_03
```

公共库的 `business_database` 保存库名、主机和端口。只有可信运维人员才能修改登记信息。即使登记表为空，启动和迁移也能按配置连接默认业务库。登记同名库后，启动、迁移和请求都使用登记地址，连接失败时不会回退到旧地址。服务启动时若连不上默认库，会记录警告，下次访问该库时重试。其他业务库首次访问时再连接。请求始终按租户选库。新增主机无需改配置或重启。

## 更换已有业务库的地址

先确认新地址指向同一个逻辑库，配置的业务账号有权访问。切换只改变连接去向，不会复制数据。若新旧实例独立存储，先安排数据同步，确保旧请求在切换后提交的写入也能同步过去。

在公共库执行下面的 MySQL 语句。库名保持不变，主机与端口一起更新。

```sql
UPDATE business_database
SET host = 'db4.example.com', port = 3307, updated_at = UTC_TIMESTAMP(6)
WHERE name = 'shop_biz_03';
```

提交后，各服务进程在下一次选库时使用新地址，无需重启。并发选库时，如果查询期间同名池已换到另一个地址，服务会重新查表确认。已选库的请求和事务继续使用旧池，最后一个请求结束后旧池关闭。新池打开失败时本次请求报错，后续请求会重试，不会回到旧地址写入。确认所有实例都已切换、旧请求都已结束且数据同步完成后，再下线旧地址。

下一章：[9. 上线](09-ship.md)
