This project shows batch book import (asynchronous tasks): one HTTP request submits a batch of books. The server only sends one
message per book to topic `book.import` and stores nothing. Consumer group `book.importer` checks each book and registers it
by ISBN; another spelling of the same ISBN does not overwrite the registered book, and invalid books go to the dead letter
topic `book.importer.dlq`. The code is in `internal/module/book` (catalog) and `internal/module/bookimport` (import); the
topics, producer and consumer group are in the `queue` section of `config/config.yaml`.

The outputs below are in English. The generated config sets `lang.default_language: zh-CN`, so the command line gets
Chinese; set it to `en` for English.

Run only `make run`, **not** `make consumer` (consuming is paused), and submit three books:

```bash
curl -s localhost:8080/books/import --json '[
  {"isbn":"978-0-13-235088-4","title":"Clean Code"},
  {"isbn":"9780132350884","title":"Clean Code (another title)"},
  {"isbn":"invalid","title":"Bad"}]'
# {"accepted":3}
go run ./cmd/app book list | grep total       # "total": 0: nothing is stored yet
go run ./cmd/app queue consumer lag           # the LAG of book.importer adds up to 3
```

Run `make consumer` in another terminal. When it has caught up:

```bash
go run ./cmd/app book list                    # "total": 1, titled Clean Code: the second message did not overwrite it
go run ./cmd/app queue consumer lag           # every LAG is 0
go run ./cmd/app queue dead-letter list       # book.importer has 1 dead letter (PENDING 1)
go run ./cmd/app queue dead-letter show book.importer
#   mqueue.error:     bookimport: invalid book "invalid": ISBN invalid is invalid: use 13 digits with a correct check digit; ...
#   value:            {"isbn":"invalid","title":"Bad"}
```

Fix the invalid book and submit it again (`POST /books/import`); skip the old dead letter with
`go run ./cmd/app queue dead-letter skip book.importer --all`: its data is unchanged, so replaying it would fail again.
Temporary failures such as database errors are retried in place (`attempts`, `backoff`) and go to the dead letter topic when
the attempts run out; after the fix, replay them with `queue dead-letter replay book.importer --all`. A registered book is
never registered twice or overwritten.
