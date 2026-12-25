# Chapter 2 Write your own module: reviews

[简体中文](02-module.md) | English

In this chapter you add a review module `review` to the library: generate it with `module new`, add a field that links a review to a book, and check that the book exists before saving.

## Goal

- Generate a module with `drugox module new` and know what it generates.
- Add a column to an existing table with `migrate new`.
- Call one module from another.

## Prerequisites

- The `library` project from chapter 1, with `make init` done and book 1 registered.
- Run all commands in `library/`.

## Steps

1. Generate the module:

   ```bash
   drugox module new review
   ```

   The output lists the three things it did:
   - generated `internal/module/review/`;
   - added a migration that creates the table, `000002_<date>_create_reviews.review.sqlite.sql`, in `migrations/default/`, numbered after the book migration;
   - registered `review.Module()` in `Modules` in `cmd/app/main.go`, after `book.Module()`.

2. Look at the structure of the module:

   ```text
   internal/module/review/
     module.go       wiring: Boot creates data → biz → service, then the HTTP routes and commands are attached
     entry/          entry points: http.go is the HTTP API, cmd.go is the command line
     service/        ReviewService: turns the input (Input) into biz parameters, calls biz, turns the result into the output (Output)
     biz/            the business object Review and NewReview that builds it, the parameters (Params), the storage interface ReviewRepo, the business rules ReviewUsecase; validation and defaults are here
     data/           the ReviewRepo implementation: reads and writes the reviews table in the default database with gorm
     translations/   translations of the module's messages
   ```

   Dependencies point entry → service → biz ← data. For what each layer holds and what it does not do, see [architecture: layers inside a module](../architecture.md#模块内的分层).

3. Create the table and try the generated module:

   ```bash
   make init
   go run ./cmd/app review create --name "Worth reading" --description "A classic"
   go run ./cmd/app review list
   ```

   The generated module has three fields: name, description and status. The command line has `create`, `get` and `list`; HTTP has full create, read, update, delete and paging. `go run ./cmd/app route list` lists every route.

4. Create a migration that adds a column `book_id`:

   ```bash
   drugox migrate new review add_book_id
   ```

   It creates an empty file `migrations/default/000003_<date>_add_book_id.review._.sql`; the `_` in the name means the file applies to every database. Write in it:

   ```sql
   ALTER TABLE reviews ADD COLUMN book_id INTEGER NOT NULL DEFAULT 0;
   ```

   `000002` has already been applied. A migration that has been applied must not change, so changing a table always means a new migration. A `book_id` of 0 means the review is not linked to a book.

5. Add the field to each layer:
   - `Review` in `biz/review.go` and `ReviewOutput` in `service/review.go`: add `BookID uint64` after `Description`; the one in service gets the tag `json:"book_id"`. The two structs must keep their fields in the same order, because `toReviewOutput` converts one type to the other directly.
   - `biz/review.go`: add `` BookID uint64 `json:"book_id"` `` to `CreateReviewParams` and `UpdateReviewParams`; pass `BookID: p.BookID` when `NewReview` and `UpdateReview` build the `Review`. Validation rules also go on these two structs, in `validate` tags; `book_id` needs none.
   - `data/review.go`: add `BookID uint64` to `record`; add a `BookID` line to both `toBiz` and `toRecord`; add `"book_id": p.BookID` to the map that `Update` writes.
   - `service/review.go`: add `` BookID uint64 `json:"book_id"` `` to `CreateReviewInput` and `UpdateReviewInput`; pass `BookID: in.BookID` when `CreateReview` and `UpdateReview` build the `biz.CreateReviewParams` and `biz.UpdateReviewParams`.
   - `entry/cmd.go`: add a flag to `create`:

     ```go
     f.Uint64Var(&in.BookID, "book-id", 0, mlang.T(lctx, "ID of the book reviewed, 0 for none"))
     ```

6. Check in the service that the book exists. A service only calls usecases, across modules too, so it uses the book module's `BookUsecase`. Add this to `service/review.go`, where `bookbiz` is `example.com/library/internal/module/book/biz`:

   ```go
   type ReviewService struct {
   	uc *biz.ReviewUsecase
   	// Books 是 book 模块的业务规则，在模块的 Boot 里设置，用来检查图书存在。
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

   The comments are in Chinese because the project's conventions ask for Chinese comments. `CreateReview` and `UpdateReview` call it before calling the usecase:

   ```go
   	if err := s.checkBook(ctx, in.BookID); err != nil {
   		return nil, err
   	}
   ```

7. Declare the dependency in `module.go` and get the book usecase. Import `example.com/library/internal/module/book`:

   ```go
   		Requires: []string{"book"}, // book 要在 main.go 里注册在 review 前面
   		Boot: func(_ context.Context, a *app.App) error {
   			// ……生成的代码，创建 svc 之后加：
   			books, err := book.NewUsecase(a) // book 模块导出的构造函数，用同一个业务库和缓存
   			if err != nil {
   				return err
   			}
   			svc.Books = books
   			return nil
   		},
   ```

   With `Requires`, app checks at startup that book is registered and comes before review. Modules boot in the order they are registered, so book is ready when review's `Boot` runs.

8. Turn "book not found" into a message. Add a case to both `httpError` in `entry/http.go` and `cmdError` in `entry/cmd.go`, before the case for `biz.ErrNotFound`:

   ```go
   	case errors.Is(err, bookbiz.ErrNotFound):
   		return mhttpx.NotFound(mlang.T(ctx, "Book not found")) // cmd.go 里写 errors.New(mlang.T(ctx, "Book not found"))
   ```

   In `cmd.go` the line is `return errors.New(mlang.T(ctx, "Book not found"))`.

9. Update the translations. `make lang` extracts the text to translate from the code and adds two empty entries to `internal/module/review/translations/zh-CN.toml`. Fill them in:

   ```toml
   ["Book not found"]
   other = "图书不存在"

   ["ID of the book reviewed, 0 for none"]
   other = "评论的图书 ID，0 表示不关联"
   ```

10. Apply the migration and try again:

    ```bash
    make init                                                        # applies 000003, which adds the column
    go run ./cmd/app review create --name "Must read" --book-id 1    # "book_id": 1
    go run ./cmd/app review create --name "Lost" --book-id 99        # 错误：图书不存在 (book not found)
    go test ./internal/module/review/...
    ```

    With the server running, the HTTP API behaves the same way:

    ```bash
    curl -s localhost:8080/reviews --json '{"name":"Lost","book_id":99}'
    # {"type":"about:blank","title":"未找到","status":404,"detail":"图书不存在",...}
    ```

    Before committing, run `make check`: it checks formatting and runs vet, golangci-lint and the unit tests (the first run installs golangci-lint into `./bin`).

## Expand your understanding

- **Use only what another module exports**: here that is `book.NewUsecase`, and book's `biz.BookUsecase` and `biz.ErrNotFound`. To change another module's data in the same transaction, such as taking a copy out of stock when lending a book, see chapter 4.
- **What a module declares**: its name, dependencies and translations, and the callbacks `Boot`, `Routes`, `Commands`, `Jobs`, `Consumers` and `Shutdown`; see [app: modules](../../app/README.md#模块).
- **Adding features at generation**: `--with-queue` and `--with-job` add a message queue and a background job; chapters 3 and 5 cover them. Generated modules are not split by tenant; chapter 6 shows how to change that. For module names (`order_item`, `--plural`), `--no-register` and `--dry-run`, see [drugox CLI: add modules and migrations](../../cmd/drugox/README.md#添加模块和迁移).
- **Names are not unique**: generated modules allow duplicate names; to make them unique, see [drugox CLI: add modules and migrations](../../cmd/drugox/README.md#添加模块和迁移).
- **Rules for migrations**: file names, one file per database, forward only; see [mmigrate: migration files](../../mmigrate/README.md#迁移文件).
- **Messages and translations**: write the English source text in `mlang.T` and put the translations in the module's `translations/` directory. The project's `translations/` can override any translation; see [app: translations](../../app/README.md#翻译) and [mlang](../../mlang/README.md).
- **Adding another resource to an existing module**: `module new` only generates new modules and never changes existing ones. To add another table with create, read, update and delete to an existing module, run `drugox module resource add <module> <resource>`, for example `drugox module resource add review review_reply`; see [drugox CLI: add a resource to an existing module](../../cmd/drugox/README.md#给已有的模块加一个资源) (in Chinese).
- **Let an AI coding assistant add features**: to add an endpoint, a command, a job or messages to an existing module, hand the work to an AI coding assistant such as Claude Code or Codex. In the generated project, `AGENTS.md` (referenced by `CLAUDE.md`) indexes the instructions in `docs/agent/`. They tell the assistant to generate a temporary reference module with `module new <entity>_ref --no-register`, rename and move its code, delete the reference, and run `make check`. So you only say what you want, for example "add a background job to the review module that deletes reviews inactive for more than a year". The code it writes has the same layers and names as what `module new` generates. Features the project cannot have (a queue in a project without one, for example) get no instructions, and `AGENTS.md` says they cannot be added.

## Related concepts

- [Architecture: layers inside a module](../architecture.md#模块内的分层)
- [app: module dependencies](../../app/README.md#模块依赖)
- [mmigrate: forward only](../../mmigrate/README.md#只能往前)

Previous: [Chapter 1 Install and run the library](01-run.en.md) · Next: [Chapter 3 Bulk import: message queues](03-queue.en.md)
