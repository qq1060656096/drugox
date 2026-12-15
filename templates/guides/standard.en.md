This project shows borrowing and returning books (transactions and concurrency): readers, borrowing, returning and the library's lending policy
(how many books a reader may have, and for how many days). Borrowing checks the reader's limit, takes a copy and records the
loan in one transaction, so when two requests borrow the last copy at the same time only one succeeds. Returning records the
return and puts the copy back in one transaction, and a failure on the way rolls both back. After each commit the book's
cached details are deleted, so lookups show the committed number of available copies. The code is in `internal/module/book`
(catalog and stock) and `internal/module/lending` (lending); no message queue is needed.

The outputs below are in English. The generated config sets `lang.default_language: zh-CN`, so requests without
`Accept-Language` get Chinese; set it to `en` for English.

After `make init`, add a book with a single copy and two readers:

```bash
go run ./cmd/app book add --isbn 9780132350884 --title "Clean Code" --copies 1
go run ./cmd/app lending reader add --name Alice     # reader 1
go run ./cmd/app lending reader add --name Bob       # reader 2
go run ./cmd/app lending policy show                 # by default 5 books for 30 days; change it with lending policy set
```

With the server running (`make run`; borrowing and returning are HTTP only):

```bash
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'   # "available":1
# two readers borrow the only copy at the same time: one 201, one 409 (no copies available)
for r in 1 2; do
  curl -s -o /dev/null -w "reader $r: %{http_code}\n" localhost:8080/loans --json "{\"reader_id\":$r,\"book_id\":1}" &
done; wait
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'   # "available":0
curl -s -X POST localhost:8080/loans/1/return                   # 200, returned_at is set
curl -s -X POST localhost:8080/loans/1/return                   # 409, "detail":"The loan has already been returned"
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'   # "available":1
```

To rehearse a failure on the way, set `lending.fail_return` to `true` in `config/config.yaml` (`make run` restarts by itself),
then borrow and return again:

```bash
curl -s localhost:8080/loans --json '{"reader_id":1,"book_id":1}'   # 201, loan 2
curl -s -X POST localhost:8080/loans/2/return
# 500, "detail":"Return failed on purpose (lending.fail_return); nothing was changed"
curl -s localhost:8080/books/1 | grep -o '"available":[0-9]*'      # still 0
curl -s 'localhost:8080/readers/1/loans?active=true'               # loan 2 is still open
curl -s localhost:8080/readers/1                                  # active_loans is still 1
```

The stock, the loan and the reader's count roll back together, and the cached details match what was committed. Set
`fail_return` back to `false` and the return succeeds. The loan limit, concurrent borrowing and the rollback are also covered
by the tests in `internal/module/lending/data` (`make test`).
