This project shows book management (basics): register books from the command line; look them up, change and delete them over HTTP.
An ISBN, with spaces and hyphens removed, is unique in the library, and registering it again never overwrites the book.
The code is in `internal/module/book`; the tables are in the migrations of module `book` under `migrations/business/`.

The outputs below are in English. The generated config sets `lang.default_language: zh-CN`, so the command line and
requests without `Accept-Language` get Chinese; set it to `en` for English.

After `make init`, register books:

```bash
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code" --copies 2
# {
#   "id": 1,
#   "isbn": "9780132350884",
#   "title": "Clean Code",
#   "copies": 2,
#   "available": 2,
#   ...
# }
go run ./cmd/app book add --isbn "978 0132350884" --title "Another"
# Error: ISBN 9780132350884 is already registered as book 1
go run ./cmd/app book add --isbn invalid --title "Bad"
# Error: ISBN invalid is invalid: use 13 digits with a correct check digit; spaces and hyphens are ignored
```

With the server running (`make run`):

```bash
curl -s localhost:8080/books/1                     # details{{if ne .Cache "none"}}, read through cache.bins.default{{end}}
curl -s -X PUT localhost:8080/books/1 --json '{"title":"Clean Code (2nd)","copies":3}'
curl -s localhost:8080/books --json '{"isbn":"9780134190440","title":"The Go Programming Language"}'   # 201, book 2
curl -s localhost:8080/books --json '{"isbn":"978-0-13-419044-0","title":"Again"}'
# 409, "detail":"ISBN 9780134190440 is already registered as book 2"
curl -s -X DELETE -w '%{http_code}\n' localhost:8080/books/2   # 204
curl -s localhost:8080/books/2                     # 404, "detail":"Book not found"
```

Stop the server and start it again: `go run ./cmd/app book list` still has book 1 with its new title. The data is in{{if eq .DB "sqlite"}} `runtime/app.db`{{else}} the business database (`DB_DSN` in `.env`){{end}}.
A book with copies on loan cannot be deleted, and its copies cannot drop below the number on loan (409); lending is in the profile `standard`.
