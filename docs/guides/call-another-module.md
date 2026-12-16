# 新模块调用 book 模块

简体中文 | [English](call-another-module.en.md)

命令在生成项目的根目录运行。改代码的地方只列出要加的内容，其余保持生成时的样子。

例子：在图书示例 `lite` 的项目里加书评模块 `review`。书评可以关联一本书（`book_id`），关联的书必须存在。

```bash
drugox new library -m example.com/library --example lite
cd library
go tool drugox module new review   # 注册在 book.Module() 后面
```

**1. 加字段 `book_id`。** 还没运行过 `make init`，可以直接改生成的迁移：

- `migrations/business/000002_<日期>_create_reviews.review.sqlite.sql`：在 `description` 那一行后面加 `book_id INTEGER NOT NULL DEFAULT 0,`，0 表示不关联图书。
- `biz` 的 `Review`、`data` 的 `record`、`service` 的 `Review`：在 `Description` 后面加 `BookID uint64`，`record` 和 `service.Review` 的标签写 `json:"book_id"`。`biz.Review` 和 `service.Review` 的字段顺序要一样，`toReview` 是直接做类型转换的；`data` 的 `toBiz`、`toRecord` 各加一行 `BookID`。
- `service` 的 `CreateReviewRequest`、`UpdateReviewRequest` 加 `` BookID uint64 `json:"book_id"` ``；`CreateReview` 和 `UpdateReview` 构造 `biz.Review` 时带上 `BookID: in.BookID`。
- `data` 的 `Update` 里更新的 map 加 `"book_id": p.BookID,`。
- `entry/cmd.go` 的 `create` 加参数：`f.Uint64Var(&req.BookID, "book-id", 0, "ID of the book reviewed")`。

**2. 在 service 里检查图书。** service 只调用 usecase，跨模块时也一样：用 book 模块的 `BookUsecase`。`internal/module/review/service/review.go`，`bookbiz` 是 `example.com/library/internal/module/book/biz`：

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

`CreateReview` 和 `UpdateReview` 在校验之后、保存之前调用它：

```go
	if err := s.checkBook(ctx, in.BookID); err != nil {
		return nil, err
	}
```

**3. 在模块里声明依赖、拿到 book 的 usecase。** `internal/module/review/module.go`，要导入 `example.com/library/internal/module/book`：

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

**4. 把“图书不存在”转成提示。** `entry/http.go` 的 `httpError` 和 `entry/cmd.go` 的 `cmdError` 各加一个分支，`bookbiz` 同上：

```go
	case errors.Is(err, bookbiz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Book not found")) // cmd.go 里写 errors.New(mlang.T(ctx, "Book not found"))
```

“Book not found”的译文 book 模块里已经有了。

**5. 运行。**

```bash
make init
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"   # 图书 1
go run ./cmd/app review create --name "Worth reading" --book-id 1        # "book_id": 1
go run ./cmd/app review create --name "Lost" --book-id 99                # 错误：图书不存在
curl -s localhost:8080/reviews --json '{"name":"Lost","book_id":99}'    # 404，"detail":"图书不存在"（make run 运行时）
go test ./internal/module/review/...
```

用别的模块时，只用它导出给别人用的东西，这里是 `book.NewUsecase`、book 的 `biz.BookUsecase` 和 `biz.ErrNotFound`。要在同一个事务里改别的模块的数据，比如借书时扣库存，看示例 `standard` 里 `lending` 怎么用 book 的 `stock` 包。

