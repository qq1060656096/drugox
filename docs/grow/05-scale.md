# 5. 一个实例不够了：换成 MySQL 和 Redis

简体中文 | [English](05-scale.en.md)

**遇到了什么**：逛的人和订单都多了，要开几个实例。先看看现在直接多开一个会怎样。

8080 的服务不要停，另开一个终端，再启动一个实例：

```bash
HTTP_ADDR=:8081 go run ./cmd/app serve
```

先从 8081 查一次，再通过 8080 修改：

```bash
curl -s localhost:8081/v2/products/1
curl -s -X PUT -H 'Content-Type: application/json' -d '{"name":"Keyboard Max","description":"Mechanical, 87 keys"}' localhost:8080/products/1
curl -s localhost:8081/v2/products/1      # 还是 Keyboard Pro：8081 读的是自己那份缓存
```

缓存在各自的进程里，一个实例改了，别的实例不知道。SQLite 也只是一个本地文件，实例换到另一台机器上就读不到了。

**怎么做**：缓存换成 Redis，数据库换成 MySQL，所有实例用同一份。业务代码一行不用改，换的都是能生成出来的东西。

## 换数据库和缓存

停掉前面的所有进程。用同样的模块路径生成一个 MySQL 和 Redis 的项目，照前面那样生成三个模块，再把写好的业务代码整个拷过去：

```bash
cd ..
drugox new shop-big --mod-path shop --db mysql --cache redis --queue database
cd shop-big
drugox module new product
drugox module new order --with-queue
drugox module new shipment
drugox module consumer add shipment --connection main --topic order.created --group shipment.create
cp -R ../shop/internal/module internal/
```

用 Docker 启动 MySQL 和 Redis，建好表、topic 和消费组：

```bash
cp .env.example .env
make up
make init
```

端口 13306 或 16379 被占用时，按 `.env` 里的说明换一个。

## 开四个进程

开四个终端，在 `shop-big/` 里各执行一条：

```bash
go run ./cmd/app serve
HTTP_ADDR=:8081 go run ./cmd/app serve
make consumer
make consumer
```

```text
请求 ──> HTTP :8080、HTTP :8081 ──> MySQL（数据和消息）、Redis（缓存）
消息 ──> 消费者 1、消费者 2     ──> MySQL
```

再做一遍刚才的事。这是一个新的库，先上架一件商品：

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Keyboard","description":"Mechanical, 87 keys"}' localhost:8080/products
curl -s localhost:8081/v2/products/1
curl -s -X PUT -H 'Content-Type: application/json' -d '{"name":"Keyboard Pro","description":"Mechanical, 87 keys"}' localhost:8080/products/1
curl -s localhost:8081/v2/products/1      # Keyboard Pro：两个实例用同一份缓存
```

再连着下几单：

```bash
for buyer in Alice Bob Carol Dave Erin Frank; do
  curl -s -H 'Content-Type: application/json' -d '{"name":"'$buyer'","description":"1 x Keyboard"}' localhost:8081/orders
done
```

两个消费者在同一个消费组里。少量订单可能集中到一个消费者。观察 `shipment message handled` 日志，再执行 `go run ./cmd/app queue status`，等 `shipment.create` 的积压和死信数都变成 0。

在一个消费者终端按 Ctrl+C，再下一单。等剩下的消费者处理完成，用订单接口返回的 ID 查询发货单。新库按前面的顺序操作时，这个 ID 应该是 7。

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Grace","description":"1 x Keyboard"}' localhost:8080/orders
curl -s localhost:8081/shipments/7
# {"id":7,"name":"Grace",...}
```

这个 topic 有 3 个分区，所以最多 3 个消费者同时干活，再多的闲着。

## 用到真实的项目上

这里新建了一个目录，是为了看清楚什么变了、什么没变。真实的项目已经有仓库和数据，要多做几件事：

- **代码**。在分支上对比两个项目，逐项合并驱动注册、依赖和配置，保留现有的入口、自定义配置和迁移历史。
- **表结构**。准备 MySQL 迁移，在空库里执行，再用这个库跑模块测试。
- **数据**。先演练导入，保留原主键，导入后每张表新建一条试试。切换时暂停写入，等旧队列消费完，再做最后一次同步。核对行数和抽样记录后切换流量，保留原库用于恢复。

  MySQL 的自增 ID 会接着导入的最大值往下排。换成 PostgreSQL 时不会：新建还是从 1 开始，和导入的主键冲突，返回 500。每次导入后，对每张有自增主键的表执行一次：

  ```sql
  SELECT setval(pg_get_serial_sequence('products', 'id'), max(id)) FROM products;
  ```

  SQL Server 的自增 ID 也会跟上，但导入前要对这张表执行 `SET IDENTITY_INSERT products ON`，导完再改回 `OFF`，否则不让写入 ID。
- **Redis 断开时**。商品详情记一条日志、直接查库，照样返回 200，只是每次多等约半秒。Redis 连得上但不回话时要等到超时，默认 5 秒以上，在 `redis.default` 里把 `dial_timeout`、`read_timeout` 改小，如 `200ms`。断开期间改过的商品，恢复后可能还读到旧的，最长到缓存过期（10 分钟）。
- **就绪探针**。`/readyz` 也检查 Redis，断开时仍然返回 503，不管商品能不能查。用它决定要不要给实例转发请求的话，所有实例会一起被摘掉。想让它们继续接请求，探针改用 `/healthz`，对 `/readyz` 只告警。

小店已经长成了大项目：三个模块，四个进程，进程可以分到几台机器上，不够时再加。再往后会遇到什么，见[继续长大](README.md#继续长大)。
