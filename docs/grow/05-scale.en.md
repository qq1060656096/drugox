# 5. One instance is not enough: move to MySQL and Redis

[简体中文](05-scale.md) | English

**What happened**: there are more visitors and more orders, and you need several instances. First see what happens if you simply start another one now.

Leave the service on 8080 running, and start another instance in another terminal:

```bash
HTTP_ADDR=:8081 go run ./cmd/app serve
```

Look the product up on 8081, then change it through 8080:

```bash
curl -s localhost:8081/v2/products/1
curl -s -X PUT -H 'Content-Type: application/json' -d '{"name":"Keyboard Max","description":"Mechanical, 87 keys"}' localhost:8080/products/1
curl -s localhost:8081/v2/products/1      # still Keyboard Pro: 8081 reads a cache of its own
```

Each process has its own cache, so when one instance changes a product, the others do not know. SQLite is only a local file, too: an instance on another machine cannot read it.

**What to do**: move the cache to Redis and the database to MySQL, so that all instances share them. Not a line of business code changes; everything that does can be generated.

## Change the database and the cache

Stop all the processes. Generate a project with MySQL and Redis under the same module path, generate the three modules as before, and copy over all the business code you have:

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

Start MySQL and Redis with Docker, and create the tables, the topics and the consumer groups:

```bash
cp .env.example .env
make up
make init
```

If port 13306 or 16379 is taken, choose another one as described in `.env`.

## Run four processes

Open four terminals and run one of these in each, in `shop-big/`:

```bash
go run ./cmd/app serve
HTTP_ADDR=:8081 go run ./cmd/app serve
make consumer
make consumer
```

```text
requests ──> HTTP :8080, HTTP :8081 ──> MySQL (data and messages), Redis (cache)
messages ──> consumer 1, consumer 2   ──> MySQL
```

Do the same again. The database is new, so add a product first:

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Keyboard","description":"Mechanical, 87 keys"}' localhost:8080/products
curl -s localhost:8081/v2/products/1
curl -s -X PUT -H 'Content-Type: application/json' -d '{"name":"Keyboard Pro","description":"Mechanical, 87 keys"}' localhost:8080/products/1
curl -s localhost:8081/v2/products/1      # Keyboard Pro: both instances share one cache
```

Then place several orders in a row:

```bash
for buyer in Alice Bob Carol Dave Erin Frank; do
  curl -s -H 'Content-Type: application/json' -d '{"name":"'$buyer'","description":"1 x Keyboard"}' localhost:8081/orders
done
```

Both consumers belong to the same group. A small batch can land on one consumer. Check for `shipment message handled` and run `go run ./cmd/app queue status` until `shipment.create` has zero lag and no dead letters.

Stop one consumer with Ctrl+C. Place another order, then wait for the remaining consumer to handle it before looking up the shipment. Use the ID printed by the order API. On a fresh database it should be 7.

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Grace","description":"1 x Keyboard"}' localhost:8080/orders
curl -s localhost:8081/shipments/7
# {"id":7,"name":"Grace",...}
```

This topic has 3 partitions, so at most 3 consumers work at the same time; any more would be idle.

## Do it in a real project

This page uses a new directory so that you can see what changes and what does not. A real project already has a repository and data, which takes a few more steps:

- **Code**. Compare the generated projects on a branch. Bring over the driver registrations, dependencies and configuration you need. Preserve existing entry points, settings and migration history.
- **Schema**. Prepare the MySQL migrations, apply them to an empty database and run the module tests against it.
- **Data**. Rehearse copying the data, including primary keys, and create one new row in every table afterwards. Plan a final write pause, drain the old queue and compare row counts and sample records before switching traffic. Keep the original database for recovery.

  On MySQL, new IDs continue after the largest imported one. On PostgreSQL they do not: new rows still start at 1, collide with the imported primary keys and return 500. After every import, run this once for each table with an auto-increment primary key:

  ```sql
  SELECT setval(pg_get_serial_sequence('products', 'id'), max(id)) FROM products;
  ```

  On SQL Server new IDs also continue, but it refuses explicit IDs until you run `SET IDENTITY_INSERT products ON` for the table. Turn it `OFF` again after the import.
- **When Redis is down**. A product read logs a warning, goes to the database and still returns 200, about half a second slower each time. If Redis accepts connections but does not answer, every read waits for the timeout, 5 seconds or more by default: lower `dial_timeout` and `read_timeout` under `redis.default`, for example to `200ms`. A product changed during the outage may be served with its old value afterwards, until the cache entry expires (10 minutes at most).
- **Readiness probe**. `/readyz` checks Redis too and still returns 503 while it is down, whether or not products can be read. If it decides which instances get requests, all of them are taken out at once. To keep serving, point the probe at `/healthz` and only alert on `/readyz`.

The small shop has grown into a big project: three modules and four processes, which can run on several machines, with more added when needed. For what may come up next, see [Keep growing](README.en.md#keep-growing).
