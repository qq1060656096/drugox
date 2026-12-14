# drugox-queue

[简体中文](README.md) | English

`book` is the only example module. Submit batches over HTTP or the CLI. The `book.importer` consumer group runs in a separate process, validates each book, and saves it once per ISBN. Books live in `runtime/app.db`; messages and consumer offsets live in `runtime/queue.db`. No MySQL, Redis, or Kafka required. See [AGENTS.md](AGENTS.md) for development conventions.

## Run locally

You need Go 1.27 or later and a C compiler (the SQLite driver requires cgo). From the generated project root, run:

```bash
cp .env.example .env
make migrate
make run
```

`make migrate` ensures `runtime/` exists, applies migrations for `default` and `queue`, then creates the topics and consumer groups. Running it again preserves existing data. `make run` starts the HTTP server with hot reload on `:8080` by default. `serve` does not consume messages. Leave the consumer stopped for now.

## Watch the queue drain

In another terminal, submit a batch. The first book is valid, the second has the same ISBN as the first, and the third has an invalid ISBN.

```bash
curl -i http://localhost:8080/books/import -H 'Content-Type: application/json' -d '[
  {"isbn":"978-0-13-235088-4","title":"Clean Code"},
  {"isbn":"9780132350884","title":"Duplicate"},
  {"isbn":"invalid","title":"Invalid Book"}
]'
curl -sS http://localhost:8080/books
go run ./cmd/app queue consumer lag
```

`202 {"accepted":3}` means three messages have been written to `book.import`, **not that three books have been saved**. On a fresh database the list is still empty, and the total lag for `book.importer` is 3.

In a separate terminal, start the consumer (Ctrl-C to stop; restart after changing code):

```bash
make consumer
```

Once the lag drops to zero, inspect the results:

```bash
go run ./cmd/app book list
go run ./cmd/app book get 1
go run ./cmd/app queue dead-letter show book.importer --limit 10
```

On the first run, you get one copy of `Clean Code` and one dead letter for the invalid ISBN. If you already have data, replace `1` with the actual ID from the list. You can submit the same JSON format from a file or stdin instead of HTTP:

```bash
printf '%s\n' '[{"isbn":"9780131103627","title":"The C Programming Language"}]' | go run ./cmd/app book import
# Alternatively, run go run ./cmd/app book import books.json
```

## API and failure handling

| HTTP endpoint | Behavior |
| --- | --- |
| `POST /books/import` | Submit a JSON array of 1–100 books, up to 1 MiB. Invalid format returns 400, invalid batch size returns 422, and only a successful batch publish returns 202 |
| `GET /books?page=1&size=20` | List books by descending ID, with `items`, `total`, `page`, and `size` |
| `GET /books/{id}` | Get a stored book, or 404 if missing |
| `PUT /books/{id}` | Change the title with `{"title":"New title"}`. The ISBN is immutable |
| `DELETE /books/{id}` | Delete the book and return 204. The same ISBN can be imported again |

- The `book` producer removes spaces and hyphens from each ISBN and uses it as the key. It calls synchronous `Send` once per batch, with one message per book. A failed send does not guarantee that nothing was written. Resubmitting a duplicate ISBN will not overwrite an existing title.
- The consumer checks the ISBN-13 prefix and checksum. Titles must have 1–200 characters after trimming. Malformed messages and invalid fields are not retried; they go straight to `book.importer.dlq` without blocking other books in the batch.
- Database failures are retried in place, five attempts in total with a delay that starts at one second and doubles each time. Messages that still fail become dead letters. `queue dead-letter replay book.importer` handles dead letters again with the same handler in the current process, which helps after an outage is fixed. Correct invalid ISBNs and resubmit them, then skip the original dead letters with `queue dead-letter skip`; replay alone cannot fix the data.

## Add modules and run tests

`drugox module new order_item` uses the `article` template from the CLI's embedded `lite` profile. It generates a plain SQLite CRUD module and a table migration in `migrations/default/`, without copying `book` topics or consumers. Follow the output to register the module in `cmd/app/main.go`, then run `make migrate`. Keep `profile: queue` in `.drugox.yaml`.

`make test` verifies imports, deduplication, and dead letters using temporary SQLite databases without external services. `make check` also runs formatting checks, vet, and lint.

## Deploy

Build on the target platform and run from the project root:

```bash
make build
./bin/drugox-queue migrate up
./bin/drugox-queue queue topic create --all
./bin/drugox-queue queue consumer create --all
./bin/drugox-queue serve                      # one process
./bin/drugox-queue queue consumer run --all   # another process
```

Run the first three steps from one place only, not in the start command of every process.

Alternatively, build a production image. Mount the same writable persistent volume at `/app/runtime` for migrations, topic and consumer group creation, the HTTP server, and the consumer to preserve both databases and their WAL files:

```bash
make docker-build
docker volume create drugox-queue-runtime
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue migrate up
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue topic create --all
docker run --rm -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer create --all
docker run -d -p 8080:8080 -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue
docker run -d -e APP_ENV=prod -v drugox-queue-runtime:/app/runtime drugox-queue queue consumer run --all
```

The image has no `.env`. Pass environment variables with `docker run -e` or your orchestrator. Run both containers on the same host and keep the volume off network file systems such as NFS.
