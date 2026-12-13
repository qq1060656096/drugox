# drugox-queue

[简体中文](README.md) | English

This profile adds a SQLite message queue to the single-host article service in `lite`. The `article` HTTP API and CLI provide CRUD operations on `runtime/app.db`. A separate `webhook` module writes incoming requests to `runtime/queue.db` for another process to consume. No cache, MySQL, Redis, or Kafka required. See [AGENTS.md](AGENTS.md) for development conventions.

## Run locally

You need Go 1.27 or later and a C compiler (the SQLite driver requires cgo). From the generated project root, run:

```bash
cp .env.example .env
make migrate
make run
```

`make migrate` ensures `runtime/` exists, applies pending migrations for both the `default` and `queue` groups, then creates the configured topics. Running it again preserves existing data. `make run` starts the HTTP server with hot reload on `:8080` by default. Use `go run ./cmd/app serve` without hot reload.

Run the consumer in a separate terminal. `serve` does not consume messages, and article operations do not require a running consumer:

```bash
make consumer          # Ctrl-C to stop; restart after changing code
```

Create an article from the CLI and read it over HTTP (replace `1` with the returned ID):

```bash
go run ./cmd/app article create --title First
curl -sS http://localhost:8080/articles/1
```

Try the queue. The endpoint returns 202 once the message is stored. The consumer logs `webhook processed` for valid JSON and sends invalid JSON straight to the dead-letter topic:

```bash
curl -X POST http://localhost:8080/webhooks/github -d '{"action":"opened"}'
curl -X POST http://localhost:8080/webhooks/github -d 'not json'
# Once the consumer has processed the messages, inspect dead letters and errors
go run ./cmd/app queue dead-letter show webhook_process --limit 10
```

## Add a module

`drugox module new order_item` copies the `entry`, `service`, `biz`, and `data` layers from `internal/module/article` and generates a SQLite table migration in `migrations/default/`. Follow the command output to register the module in `cmd/app/main.go`, then run `make migrate`. The generator does not add topics or consumers or change `migrations/queue/`. See `internal/module/webhook` for an example that uses the queue.

## Test

```bash
make test    # temporary SQLite databases; no external services required
make check   # pre-commit checks: format + vet + lint + unit tests
```

## Deploy

Build on the target platform and run from the project root:

```bash
make build
./bin/drugox-queue migrate up && ./bin/drugox-queue queue topic create
./bin/drugox-queue serve                  # one process
./bin/drugox-queue queue consumer run     # another process
```

Alternatively, build a production image. Mount the same writable persistent volume at `/app/runtime` for migrations, topic creation, the HTTP server, and the consumer to preserve both databases and their WAL files:

```bash
make docker-build
docker volume create drugox-queue-runtime
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue migrate up
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue topic create
docker run -d -p 8080:8080 -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue
docker run -d -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer run
```

The image has no `.env`. Pass environment variables with `docker run -e` or your orchestrator. Run both containers on the same host and keep the volume off network file systems such as NFS.
