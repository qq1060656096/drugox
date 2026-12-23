This project shows several libraries run independently (multi-tenancy). Each library is a tenant with its own database
({{if eq .DB "sqlite"}}`runtime/tenant_a.db` and `runtime/tenant_b.db`{{else}}{{.DBName}} {{if .TenantSchemas}}schemas{{else}}databases{{end}} `tenant_a` and `tenant_b`{{end}}), so lending
policies, books, readers and loans are separate and their IDs each start at 1. Cache keys carry the library, queue messages
carry `x-tenant-id`, and handling, retries and dead letter replays go back to the message's library. HTTP requests pick the
library with header `x-tenant-id`; commands use `--tenant-id`. The modules are those of the profile `standard-queue`:
`internal/module/book`, `lending` and `notice`.

The outputs below are in English. The generated config sets `lang.default_language: zh-CN`, so requests without
`Accept-Language` get Chinese; set it to `en` for English.

After `make init`, add data to both libraries with the same IDs but different titles and policies:

```bash
for t in a b; do
  go run ./cmd/app book add --tenant-id $t --isbn 9780132350884 --title "Branch $t: Clean Code" --copies 10   # book 1
  go run ./cmd/app book add --tenant-id $t --isbn 9780134190440 --title "The Go Programming Language"          # book 2, one copy
  go run ./cmd/app lending reader add --tenant-id $t --name Alice   # reader 1
  go run ./cmd/app lending reader add --tenant-id $t --name Bob     # reader 2
done
go run ./cmd/app lending policy set --tenant-id a --max-loans 3 --loan-days 15
go run ./cmd/app lending policy set --tenant-id b --max-loans 10 --loan-days 30
```

Run `make run` in one terminal and `make consumer` in another. First, notices with the same IDs complete in both libraries:

```bash
for t in a b; do
  curl -s -H "x-tenant-id: $t" localhost:8080/loans --json '{"reader_id":2,"book_id":2}'            # loan 1 in both
  curl -s -H "x-tenant-id: $t" localhost:8080/subscriptions --json '{"reader_id":1,"book_id":2}'
  curl -s -H "x-tenant-id: $t" -X POST localhost:8080/loans/1/return
done
go run ./cmd/app notice list --tenant-id a   # one notice, "event_id": "return:1", "reader_id": 1
go run ./cmd/app notice list --tenant-id b   # one as well: each library deduplicates on its own
```

Then each library's policy: reader 1 borrows 3 books in both, and the 4th is refused in a but lent in b:

```bash
for t in a b; do
  for i in 1 2 3 4; do
    curl -s -o /dev/null -w "$t #$i: %{http_code}\n" -H "x-tenant-id: $t" localhost:8080/loans --json '{"reader_id":1,"book_id":1}'
  done
done
# a #1-#3 are 201 and a #4 is 409 (3 books per reader in a); b #1-#4 are all 201 (10 per reader in b)
curl -s -H 'x-tenant-id: a' 'localhost:8080/readers/1/loans?active=true'   # due_at is 15 days after borrowing; 30 in b
```

Look up book 1 of both libraries in turn; with a warm cache each still gets its own title:

```bash
for i in 1 2; do for t in a b; do curl -s -H "x-tenant-id: $t" localhost:8080/books/1 | grep -o '"title":"[^"]*"'; done; done
# "title":"Branch a: Clean Code"
# "title":"Branch b: Clean Code"
# ... (the same again)
curl -s localhost:8080/books/1                        # 400, "detail":"Missing tenant": no tenant given
curl -s -H 'x-tenant-id: zzz' localhost:8080/books/1  # 400, "detail":"Unknown tenant": never another library's data
```

The project answers in `lang.default_language`, which is `zh-CN`, so without `-H 'Accept-Language: en'` the `detail` above is
Chinese ("缺少租户", "租户不存在"); see Message language below.

Recovery: the three drills of the profile `standard-queue` work here too, with `-H 'x-tenant-id: <library>'` on requests and
`--tenant-id <library>` on commands. With `fail_reader_ids: [1]` and `fail_attempts: 0`, each library gets a dead letter; set it
back to `[]` and one `go run ./cmd/app queue dead-letter replay notice.notifier --all` replays both into their own
libraries, while `go run ./cmd/app job run notice:relay` relays the outbox of every library. To add a library, see the
Tenants section below.
