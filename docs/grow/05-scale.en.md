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

Both consumer terminals show `shipment message handled`: they share the messages. Press Ctrl+C in one of them and place another order; the other consumer takes over:

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Grace","description":"1 x Keyboard"}' localhost:8080/orders
curl -s localhost:8081/shipments/7
# {"id":7,"name":"Grace",...}
```

This topic has 3 partitions, so at most 3 consumers work at the same time; any more would be idle.

## Do it in a real project

This page uses a new directory so that you can see what changes and what does not. A real project already has a repository and data, which takes a few more steps:

- **Code**: on a branch in the existing repository, overwrite the files outside `internal/module` with those of the new project, delete `cmd/app/driver.go`, `internal/infra/idbtest/sqlite.go` and every `*.sqlite.sql` in `migrations/`, then check with `git diff` and put back the configuration you had changed.
- **Migrations**: write the migrations you added yourself again in the syntax of MySQL.
- **Data**: import the data in SQLite into MySQL yourself.

The small shop has grown into a big project: three modules and four processes, which can run on several machines, with more added when needed. For what may come up next, see [Keep growing](README.en.md#keep-growing).
