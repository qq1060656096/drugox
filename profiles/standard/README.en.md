# drugox-standard

[简体中文](README.md) | English

A Go application based on [drugox](https://github.com/qq1060656096/drugox): HTTP, configuration, logging, multilingual support, MySQL, Redis, and caching, with an example module for creating, reading, updating, and deleting articles. See [AGENTS.md](AGENTS.md) for development conventions.

## Run

Requires Docker (with Compose v2).

```bash
cp .env.example .env    # local environment variables, edit as needed
docker compose up       # start MySQL 9.7, Redis 8.8, and the app
```

Before the app starts, the migrate service applies the pending database migrations (`go run ./cmd/app migrate up`). The app runs with air for hot reload: after you change a `.go`, `.yaml`, or `.toml` file, it is rebuilt and restarted automatically. The first start downloads dependencies and compiles, so it takes a while. You can also start everything in the background with `make up` (it returns once all services are healthy), follow the logs with `make logs`, and stop with `make down` (volumes are kept).

The default host ports are 8080 for the app, 13306 for MySQL, and 16379 for Redis. If a port is taken, set `APP_PORT`, `MYSQL_PORT`, or `REDIS_PORT` in `.env`; see `.env.example`.

Try it out (the default language is Chinese; use `Accept-Language` or `?lang=en` to switch):

```bash
curl http://localhost:8080/readyz                     # {"status":"ok","checks":{"database":"ok","redis":"ok"}}
curl -X POST http://localhost:8080/articles -H 'Content-Type: application/json' \
  -d '{"title":"Hello","body":"World"}'               # 201, the new article; status defaults to draft
curl http://localhost:8080/articles/1                 # get an article, cached for 5 minutes
curl 'http://localhost:8080/articles?page=1&size=20'  # paginated list, newest first
curl -X PUT http://localhost:8080/articles/1 -H 'Content-Type: application/json' \
  -d '{"title":"Hello v2","body":"World","status":"published"}'
curl -X DELETE http://localhost:8080/articles/1       # 204
curl http://localhost:8080/articles/1                 # 404, {"detail":"记录不存在",...}
```

The example module also has a command-line entry point that goes through the same validation and business logic as the HTTP API (drop the leading `docker compose exec app` when running on the host):

```bash
docker compose exec app go run ./cmd/app article create --title Hello   # create an article and print it as JSON
docker compose exec app go run ./cmd/app article get 1                  # print an article by ID
```

### Run on the host

Requires Go 1.27 or later. MySQL and Redis still run in compose; the app runs on the host:

```bash
docker compose up -d --wait mysql redis
# change DB_DEFAULT_DSN and REDIS_ADDR in .env to 127.0.0.1:13306 and 127.0.0.1:16379 (see the comments in .env.example)
go run ./cmd/app migrate up   # apply the database migrations
make run                      # run with hot reload; the first run installs air into ./bin
```

## Schema

Tables are managed with drugox's database migrations: all of the project's migration files live in `migrations/default/`, where the migrations of all modules line up in one numbered sequence in the order they were written. They are named `<number>_<date>_<name>.<module>.<driver>.sql`, such as `000001_20261212_create_articles.article._.sql` (the driver `_` means every database). `migrations/embed.go` embeds them in the program, and the app's `migrate up` command applies them by number; an applied migration never runs again. Migrations only go forward: to change a table, add a new migration instead of changing one that has run. See "表结构" (Schema) in [AGENTS.md](AGENTS.md).

```bash
drugox migrate new article add_articles_slug   # create the next migration file; write the SQL, then run make migrate
make migrate            # apply the pending migrations on the compose MySQL; run it after adding a migration
make migrate-status     # list each database's applied number and pending migrations
```

`make migrate` runs in a compose container and uses the compose addresses in `.env`. When the app runs on the host (`.env` points to host addresses), use `go run ./cmd/app migrate up` and `go run ./cmd/app migrate status` instead.

## Test

```bash
make test               # unit tests
make test-integration   # integration tests: start MySQL and Redis in compose and test on temporary databases
make check              # pre-commit checks: format + vet + lint + unit tests
```

## Build

Build an executable and run it from the project root (config files are looked up relative to the current directory):

```bash
make build
./bin/drugox-standard serve
```

Build and run the production image (it contains only the executable, `config/`, and the project-level `translations/`, and runs as a non-root user):

```bash
make docker-build
docker run --rm -p 8080:8080 -e APP_ENV=prod \
  -e DB_DEFAULT_DSN='user:password@tcp(db-host:3306)/drugox_standard?parseTime=true&loc=Local&charset=utf8mb4' \
  -e REDIS_ADDR=redis-host:6379 \
  drugox-standard
```

The image has no `.env`. Pass the environment variables referenced in the config with `docker run -e` or your orchestrator.

The migrations are embedded in the program. Before the first deployment and before each release, run `migrate up` once with the same image, and start or update the app after it succeeds:

```bash
docker run --rm -e APP_ENV=prod \
  -e DB_DEFAULT_DSN='user:password@tcp(db-host:3306)/drugox_standard?parseTime=true&loc=Local&charset=utf8mb4' \
  -e REDIS_ADDR=redis-host:6379 \
  drugox-standard migrate up
```

`migrate up` takes no lock, so several processes running it at once conflict: run it once as a step of the release, not in every replica's start command.
