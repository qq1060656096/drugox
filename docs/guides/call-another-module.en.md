# Call the book module from a new module

[简体中文](call-another-module.md) | English

Commands run in the root of the generated project. Where code changes, only what to add is shown; the rest stays as generated.

The example: add a review module `review` to a project of book example `lite`. A review can refer to a book (`book_id`), and that book must exist.

```bash
drugox new library -m example.com/library --example lite
cd library
go tool drugox module new review   # registered after book.Module()
```

**1. Add the field `book_id`.** `make init` has not run yet, so edit the generated migration directly:

- `migrations/business/000002_<date>_create_reviews.review.sqlite.sql`: after the `description` line add `book_id INTEGER NOT NULL DEFAULT 0,`; 0 means no book.
- `Review` in `biz`, `record` in `data` and `Review` in `service`: add `BookID uint64` after `Description`, tagged `json:"book_id"` in `record` and `service.Review`. Keep the field order of `biz.Review` and `service.Review` the same: `toReview` converts between them directly. Add a `BookID` line to `toBiz` and `toRecord` in `data`.
- Add `` BookID uint64 `json:"book_id"` `` to `CreateReviewRequest` and `UpdateReviewRequest` in `service`; `CreateReview` and `UpdateReview` pass `BookID: in.BookID` when they build `biz.Review`.
- Add `"book_id": p.BookID,` to the map that `Update` in `data` writes.
- Add a flag to `create` in `entry/cmd.go`: `f.Uint64Var(&req.BookID, "book-id", 0, "ID of the book reviewed")`.

**2. Check the book in the service.** A service calls only usecases, across modules too: use book's `BookUsecase`. In `internal/module/review/service/review.go`, where `bookbiz` is `example.com/library/internal/module/book/biz`:

```go
type ReviewService struct {
	uc *biz.ReviewUsecase
	// Books 是 book 模块的业务规则，在模块的 Boot 里设置，用来检查图书存在
	Books *bookbiz.BookUsecase
}

// checkBook 在 id 不为 0 时检查图书存在，不存在时返回 book 模块的 biz.ErrNotFound。
func (s *ReviewService) checkBook(ctx context.Context, id uint64) error {
	if id == 0 || s.Books == nil {
		return nil
	}
	_, err := s.Books.GetBook(ctx, id)
	return err
}
```

`CreateReview` and `UpdateReview` call it after validation and before saving:

```go
	if err := s.checkBook(ctx, in.BookID); err != nil {
		return nil, err
	}
```

**3. Declare the dependency and get book's usecase in the module.** In `internal/module/review/module.go`, importing `example.com/library/internal/module/book`:

```go
		Requires: []string{"book"}, // book 要在 main.go 里注册在 review 前面
		Boot: func(_ context.Context, a *app.App) error {
			// ...the generated code; after svc is created, add:
			books, err := book.NewUsecase(a) // book 模块导出的构造函数，用同一个业务库和缓存
			if err != nil {
				return err
			}
			svc.Books = books
			return nil
		},
```

**4. Turn "book not found" into a message.** Add a case to `httpError` in `entry/http.go` and to `cmdError` in `entry/cmd.go`, with `bookbiz` as above:

```go
	case errors.Is(err, bookbiz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Book not found")) // in cmd.go: errors.New(mlang.T(ctx, "Book not found"))
```

The book module already translates "Book not found".

**5. Run it.**

```bash
make init
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"   # book 1
go run ./cmd/app review create --name "Worth reading" --book-id 1        # "book_id": 1
go run ./cmd/app review create --name "Lost" --book-id 99                # Error: Book not found
curl -s localhost:8080/reviews --json '{"name":"Lost","book_id":99}'    # 404, "detail":"Book not found" (while make run is running)
go test ./internal/module/review/...
```

From another module, use only what it exports for others: here `book.NewUsecase`, book's `biz.BookUsecase` and `biz.ErrNotFound`. To change another module's data in the same transaction, such as taking a copy when a book is borrowed, see how `lending` uses book's `stock` package in example `standard`.

