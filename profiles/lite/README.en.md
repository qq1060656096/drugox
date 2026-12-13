# drugox-lite

[简体中文](README.md) | English

A single-host article service with the same `article` HTTP API and CLI commands as the `standard` profile. Articles are stored directly in `runtime/app.db`, a SQLite file that persists across restarts. The project uses no cache, Redis, or queue, and you do not need a database server.

## Run locally

Install Go 1.27 or later and a C compiler (the SQLite driver requires cgo). From the generated project root, run:

```bash
cp .env.example .env
make migrate
make run
```

New projects include the `runtime/` directory. `serve` opens or creates the SQLite file but does not create tables. Run `make migrate` before using the article features. It creates the directory if missing, then applies pending migrations. Running it again does not erase data.

`make run` listens on `:8080` by default. In another terminal, create an article with the CLI, then read it over HTTP (replace `1` with the returned ID):

```bash
go run ./cmd/app article create --title Hello
curl -sS http://localhost:8080/articles/1
```

## Add a module

`drugox module new order_item` copies the `entry`, `service`, `biz`, and `data` layers from `internal/module/article` and generates a SQLite table migration under `migrations/default/`. Follow the command output to register the module in `cmd/app/main.go`, then run `make migrate` before using the new endpoints. `make test` uses temporary SQLite databases and requires no external services.

## Deploy

Build on the target platform with `make build`, or build a container image with `make docker-build`. Mount the same writable persistent volume at `/app/runtime` when running containers: run `migrate up` once, then start `serve`. Keep the database and WAL files on local disk; do not share them across hosts over a network filesystem.
