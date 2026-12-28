# 8. 加一个业务库

简体中文 | [English](08-database.en.md)

商家越来越多，现有的两个业务库快放不下了。这一章加第三个，让新注册的商家分到那里。业务代码一行不用改。

**顺序不能换**：先让程序认识新库，最后才让新商家进来。

## 登记和建表

保持第 7 章的服务运行。在终端二先登记新库，暂时不收新商家，再单独给它执行迁移。SQLite 按 `tenants.business.directory` 和库名创建 `runtime/shop_biz_03.db`。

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

[第 9 章](09-ship.md) 的 MySQL 项目在 `tenants.business` 中引用环境变量 `DB_BUSINESS_USER` 和 `DB_BUSINESS_PASSWORD`，配置一次即可。先在目标实例执行 `CREATE DATABASE shop_biz_03 CHARACTER SET utf8mb4`，并给这个账号授权。不同主机的库名也要唯一。把示例地址换成所有服务实例都能访问的主机和端口。

```bash
go run ./cmd/app tenants database add shop_biz_03 --host 127.0.0.1 --port 13306
go run ./cmd/app migrate up --group business --conn shop_biz_03
go run ./cmd/app tenants database open shop_biz_03
```

公共库的 `business_database` 保存库名、主机和端口。只有可信运维人员才能修改登记信息。运行中的每个进程首次访问时用配置中的账号和密码创建连接池，新增主机也无需改配置或重启。

下一章：[9. 上线](09-ship.md)
