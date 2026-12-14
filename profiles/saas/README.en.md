# drugox-saas

[简体中文](README.md) | English

A multi-tenant Go application based on [drugox](https://github.com/qq1060656096/drugox): HTTP, configuration, logging, multilingual support, MySQL, Redis, caching, and a message queue, with a database per tenant. Requests name their tenant in the `x-tenant-id` header. It comes with three example modules: `article`, which creates, reads, updates, and deletes articles stored in the tenant's database; `webhook`, which receives webhooks into Kafka for a consumer to process; and `mail`, which puts mail on a queue stored in MySQL for a consumer to send. See [AGENTS.md](AGENTS.md) for development conventions, and "多租户" (Multi-tenancy) there for how tenants work.

## Run

Requires Docker (with Compose v2).

```bash
cp .env.example .env    # local environment variables, edit as needed
docker compose up       # start MySQL 9.7, Redis 8.8, Kafka 4.3, the app, and the consumers
```

On its first start (with an empty volume), MySQL creates the platform database `drugox_saas` and two example tenant databases, `tenant_1` and `tenant_2` (`docker/mysql/01-tenants.sql`), for the tenant IDs `1` and `2`. Before the app starts, the migrate service applies the pending database migrations (`go run ./cmd/app migrate up`: the queue tables in the platform database, the article table in each tenant database) and then creates the configured topics (`queue topic create --all`) and consumer groups (`queue consumer create --all`) that do not exist yet. The app runs with air for hot reload: after you change a `.go`, `.yaml`, or `.toml` file, it is rebuilt and restarted automatically. The consumer service runs all consumer groups (`queue consumer run --all`) without hot reload; after changing the code, run `docker compose restart consumer`. The first start downloads dependencies and compiles, so it takes a while. You can also start everything in the background with `make up` (it returns once all services are healthy), follow the logs with `make logs`, and stop with `make down` (the MySQL volume is kept, the Kafka data is cleared).

The default host ports are 8080 for the app, 13306 for MySQL, 16379 for Redis, and 19092 for Kafka. If a port is taken, set `APP_PORT`, `MYSQL_PORT`, `REDIS_PORT`, or `KAFKA_PORT` in `.env`; see `.env.example`.

Try it out (the default language is Chinese; use `Accept-Language` or `?lang=en` to switch):

```bash
curl http://localhost:8080/readyz                     # {"status":"ok","checks":{"database":"ok","redis":"ok"}}, no tenant needed
curl -X POST http://localhost:8080/articles -H 'x-tenant-id: 1' -H 'Content-Type: application/json' \
  -d '{"title":"Hello","body":"World"}'               # 201, a new article in tenant 1; status defaults to draft
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 1'                 # get an article, cached for 5 minutes (per tenant)
curl 'http://localhost:8080/articles?page=1&size=20' -H 'x-tenant-id: 1'  # paginated list, newest first
curl -X PUT http://localhost:8080/articles/1 -H 'x-tenant-id: 1' -H 'Content-Type: application/json' \
  -d '{"title":"Hello v2","body":"World","status":"published"}'
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 2'    # 404: tenant 2's database does not have this article
curl http://localhost:8080/articles/1                        # 400, {"detail":"租户无效或缺失",...}
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 3'    # 400, {"detail":"租户不存在",...}: there is no tenant_3 database
curl -X DELETE http://localhost:8080/articles/1 -H 'x-tenant-id: 1'       # 204
curl http://localhost:8080/articles/1 -H 'x-tenant-id: 1'                 # 404, {"detail":"记录不存在",...}
```

The example module also has a command-line entry point that goes through the same validation and business logic as the HTTP API; `--tenant` names the tenant (drop the leading `docker compose exec app` when running on the host):

```bash
docker compose exec app go run ./cmd/app article create --tenant 1 --title Hello   # create an article in tenant 1 and print it as JSON
docker compose exec app go run ./cmd/app article get 1 --tenant 1                  # print an article of tenant 1 by ID
```

To add a tenant (create its database, add it to the configuration, create the tables), see "多租户" (Multi-tenancy) in [AGENTS.md](AGENTS.md).

### Message queue

The queue has two connections: `events` (Kafka) and `main` (the database driver, which stores messages in the `mqueue_` tables in the platform database). Their topics, producers, and consumer groups are in the `queue` section of `config/config.yaml`. All tenants share the topics; a message carries the tenant it was sent for, and its handler works on that tenant's data. Each example uses one of them:

```bash
# webhook (connection events, Kafka): the body is sent as it is to the topic webhook.received; the response is 202 with the partition and offset
curl -X POST http://localhost:8080/webhooks/github -H 'x-tenant-id: 1' -d '{"action":"opened"}'   # {"partition":2,"offset":0}
curl -X POST http://localhost:8080/webhooks/github -H 'x-tenant-id: 1' -d 'a=1'                   # also 202; the consumer group webhook.process finds it is not JSON and sends it to the dead letter topic without retrying

# mail (connection main, MySQL): validated, then sent to the topic mail.send; the consumer group mail.deliver sends it (the example only logs it)
curl -X POST http://localhost:8080/mails -H 'x-tenant-id: 1' -H 'Content-Type: application/json' \
  -d '{"to":"gopher@example.com","subject":"Hello","body":"Hi"}'             # 202
docker compose logs consumer   # webhook processed, mail sent, message moved to dead letter topic, all with x-tenant-id=1
```

The queue commands (run them in the consumer container, with the program it has built):

```bash
docker compose exec consumer /tmp/consumer queue topic list              # the topics and their status in Kafka and MySQL
docker compose exec consumer /tmp/consumer queue consumer lag            # each consumer group's lag on each partition
docker compose exec consumer /tmp/consumer queue dead-letter list        # each consumer group's dead letters not yet handled
docker compose exec consumer /tmp/consumer queue dead-letter show webhook.process
```

`/mails` is only a demo and has no authentication; do not deploy it to the internet as it is. For adding topics and consumer groups, the rules for handlers, and handling dead letters, see "消息队列" (Message queue) in [AGENTS.md](AGENTS.md).

### Run on the host

Requires Go 1.27 or later. MySQL, Redis, and Kafka still run in compose; the app runs on the host:

```bash
docker compose up -d --wait mysql redis kafka
# change DB_DEFAULT_DSN, DB_CLUSTER1_DSN, REDIS_ADDR, and KAFKA_BOOTSTRAP_SERVERS in .env to 127.0.0.1:13306, 127.0.0.1:13306,
# 127.0.0.1:16379, and 127.0.0.1:19092 (see the comments in .env.example)
go run ./cmd/app migrate up                 # apply the database migrations (the platform database and each tenant database)
go run ./cmd/app queue topic create --all   # create the topics
go run ./cmd/app queue consumer create --all  # create the consumer groups
make run                                    # run the HTTP server with hot reload; the first run installs air into ./bin
make consumer                               # run the consumer groups in another terminal
```

## Schema

Tables are managed with drugox's database migrations. The project's migration files are split by database into two directories: `migrations/default/` runs on the platform database and `migrations/business/` runs on each tenant database. In each directory the migrations of all modules line up in one numbered sequence in the order they were written. They are named `<number>_<date>_<name>.<module>.<driver>.sql`, such as `000001_20261212_create_articles.article._.sql` (the driver `_` means every database). `migrations/embed.go` embeds them in the program, and the app's `migrate up` command applies them by number; an applied migration never runs again. Migrations only go forward: to change a table, add a new migration instead of changing one that has run. See "表结构" (Schema) in [AGENTS.md](AGENTS.md).

```bash
drugox migrate new article add_articles_slug --group business   # create the next migration file for the tenant databases; write the SQL, then run make migrate
make migrate            # apply the pending migrations on the compose MySQL (the platform database and each tenant database); run it after adding a migration
make migrate-status     # list each database's applied number and pending migrations
```

`make migrate` runs in a compose container and uses the compose addresses in `.env`. When the app runs on the host (`.env` points to host addresses), use `go run ./cmd/app migrate up` and `go run ./cmd/app migrate status` instead.

## Test

```bash
make test               # unit tests
make test-integration   # integration tests: start MySQL and Redis in compose and test on temporary platform and tenant databases; Kafka is kfake in the test process
make check              # pre-commit checks: format + vet + lint + unit tests
```

## Build

Build an executable and run it from the project root (config files are looked up relative to the current directory):

```bash
make build
./bin/drugox-saas migrate up && ./bin/drugox-saas queue topic create --all && ./bin/drugox-saas queue consumer create --all
./bin/drugox-saas serve                      # one process
./bin/drugox-saas queue consumer run --all   # another process
```

Build and run the production image (it contains only the executable, `config/`, and the project-level `translations/`, and runs as a non-root user). The HTTP server and the consumers use the same image, in separate containers:

```bash
make docker-build
cat > prod.env <<'ENV'
APP_ENV=prod
DB_DEFAULT_DSN=user:password@tcp(db-host:3306)/drugox_saas?parseTime=true&loc=Local&charset=utf8mb4
DB_CLUSTER1_DSN=user:password@tcp(tenant-db-host:3306)/?parseTime=true&loc=Local&charset=utf8mb4
REDIS_ADDR=redis-host:6379
KAFKA_BOOTSTRAP_SERVERS=kafka-1:9092,kafka-2:9092,kafka-3:9092
ENV
docker run -d -p 8080:8080 --env-file prod.env drugox-saas
docker run -d --env-file prod.env --stop-timeout 40 drugox-saas queue consumer run --all
```

The image has no `.env`. Pass the environment variables referenced in the config with `docker run -e`, `--env-file`, or your orchestrator. On SIGTERM the consumers finish the messages in hand before exiting, which takes at most 30 seconds (`handle_timeout`), so give them a longer stop timeout.

The migrations and the queue's tables, topics, and consumer groups must be ready before the app. Before the first deployment and before each release, run `migrate up` (the platform database and each tenant database in `db_names`), `queue topic create --all`, and `queue consumer create --all` once, in this order, with the same image, and start or update the app and the consumers after they succeed. Create the tenant databases and add them to `db_names` in `config/config.yaml` first; see "多租户" (Multi-tenancy) in [AGENTS.md](AGENTS.md):

```bash
docker run --rm --env-file prod.env drugox-saas migrate up
docker run --rm --env-file prod.env drugox-saas queue topic create --all
docker run --rm --env-file prod.env drugox-saas queue consumer create --all
```

- The topics and consumer groups can be created by these two commands, or by ops from the tables of `queue topic list` and `queue consumer list`, together with the access rights; whether they can be created is up to the backend's permissions. What already exists is left alone, so the commands also run with a Kafka account that may not create topics, and fail only when a topic does not exist; in that case have ops create it before releasing. Partition counts and retention that differ from the config are only marked. To hand the MySQL part to a DBA, add `--print-sql` to print the SQL instead.
- Kafka in production usually requires authentication: set `security_protocol` of the `events` connection in `config/config.yaml` to `SASL_SSL` and add `sasl_mechanism`, `sasl_username`, and `sasl_password` (pass the values as environment variables).
- `migrate up` takes no lock, so several processes running it at once conflict: run these three steps once as part of the release, not in every replica's start command.
