# 第 2 章 写自己的模块：书评

简体中文 | [English](02-module.en.md)

这一章给图书馆加一个书评模块 `review`：先用 `module new` 生成，再加一个字段关联图书，保存前检查这本书是否存在。

## 目标

- 用 `drugox module new` 生成模块，知道它生成了哪些东西。
- 用 `migrate new` 给已经建好的表加列。
- 在一个模块里调用另一个模块。

## 前提

- 第 1 章生成的 `library` 项目，已经执行过 `make init`，登记过图书 1。
- 命令都在 `library/` 里运行。

## 步骤

1. 生成模块：

   ```bash
   drugox module new review
   ```

   输出列出它做了三件事：
   - 生成 `internal/module/review/`；
   - 在 `migrations/default/` 加一个建表迁移 `000002_<日期>_create_reviews.review.sqlite.sql`，序号接在 book 的迁移后面；
   - 在 `cmd/app/main.go` 的 `Modules` 里注册 `review.Module()`，排在 `book.Module()` 后面。

2. 看一下模块的结构：

   ```text
   internal/module/review/
     module.go       组装：Boot 里按 data → biz → service 创建，再接上 HTTP 路由和命令
     entry/          入口：http.go 是 HTTP 接口，cmd.go 是命令行
     service/        ReviewService：把输入（Input）转成 biz 的参数，调用 biz，把结果转成输出（Output）
     biz/            业务对象 Review 和造它的 NewReview、参数（Params）、存取接口 ReviewRepo、业务规则 ReviewUsecase；校验和默认值在这里
     data/           ReviewRepo 的实现：用 gorm 读写默认库里的 reviews 表
     translations/   模块的提示语译文
   ```

   依赖方向是 entry → service → biz ← data。各层放什么、不做什么，见[架构概览：模块内的分层](../architecture.md#模块内的分层)。

3. 建表，试一下生成的模块：

   ```bash
   make init
   go run ./cmd/app review create --name "Worth reading" --description "A classic"
   go run ./cmd/app review list
   ```

   生成的模块有名称、描述、状态三个字段。命令行有 `create`、`get`、`list`；HTTP 有完整的增删改查和分页，`go run ./cmd/app route list` 列出全部路由。

4. 新建迁移，给表加一列 `book_id`：

   ```bash
   drugox migrate new review add_book_id
   ```

   它生成一个空文件 `migrations/default/000003_<日期>_add_book_id.review._.sql`，文件名里的 `_` 表示适用于所有数据库。在文件里写：

   ```sql
   ALTER TABLE reviews ADD COLUMN book_id INTEGER NOT NULL DEFAULT 0;
   ```

   `000002` 已经执行过了。执行过的迁移不能再改，所以改表结构要新建迁移。`book_id` 是 0 表示不关联图书。

5. 在各层加上这个字段：
   - `biz/review.go` 的 `Review`、`service/review.go` 的 `ReviewOutput`：在 `Description` 后面加 `BookID uint64`，service 里的那个加上标签 `json:"book_id"`。两个结构体的字段顺序要一样，因为 `toReviewOutput` 直接做类型转换。
   - `biz/review.go`：`CreateReviewParams`、`UpdateReviewParams` 加 `` BookID uint64 `json:"book_id"` ``；`NewReview` 和 `UpdateReview` 构造 `Review` 时带上 `BookID: p.BookID`。校验规则也写在这两个结构体的 `validate` 标签上，`book_id` 不需要。
   - `data/review.go`：`record` 加 `BookID uint64`；`toBiz`、`toRecord` 各加一行 `BookID`；`Update` 里要更新的 map 加 `"book_id": p.BookID`。
   - `service/review.go`：`CreateReviewInput`、`UpdateReviewInput` 加 `` BookID uint64 `json:"book_id"` ``；`CreateReview`、`UpdateReview` 构造 `biz.CreateReviewParams`、`biz.UpdateReviewParams` 时带上 `BookID: in.BookID`。
   - `entry/cmd.go` 的 `create` 加一个参数：

     ```go
     f.Uint64Var(&in.BookID, "book-id", 0, mlang.T(lctx, "ID of the book reviewed, 0 for none"))
     ```

6. 在书评用例里检查图书。给 `biz/review.go` 中已有的 `ReviewUsecase` 结构体加一个字段。这样从 HTTP 和命令行创建书评会执行同一条业务规则，服务层仍只调用一个用例。

   ```go
   // CheckBook 检查要关联的图书，由模块在启动时设置。
   CheckBook func(context.Context, uint64) error
   ```

   在 `CreateReview` 的 `return uc.repo.Save(...)` 和 `UpdateReview` 的 `return uc.repo.Update(...)` 之前各加上下面这段。先校验书评参数，再查图书。图书 ID 为 0 时允许不关联，有 ID 但漏装依赖时返回错误。

   ```go
   if p.BookID != 0 {
       if uc.CheckBook == nil {
           return nil, errors.New("review: book lookup not configured")
       }
       if err := uc.CheckBook(ctx, p.BookID); err != nil {
           return nil, err
       }
   }
   ```

7. 在 `module.go` 中导入 `"example.com/library/internal/module/book"`，把 `Requires` 改成 `[]string{"book"}`。保留 `Boot` 中已有的数据库检查，在 `uc := biz.NewReviewUsecase(data.NewReviewRepo())` 之后、创建服务之前加上这段。

   ```go
   books, err := book.NewUsecase(a)
   if err != nil {
       return err
   }
   uc.CheckBook = func(ctx context.Context, id uint64) error {
       _, err := books.GetBook(ctx, id)
       return err
   }
   ```

   应用启动时会检查 `book` 是否注册在 `review` 前面。`Boot` 只负责装配。执行命令或处理请求时，`GetBook` 和书评仓储收到同一个 `ctx`，都能取到应用入口绑定的默认库。

8. 在 `entry/http.go` 和 `entry/cmd.go` 中都导入 `bookbiz "example.com/library/internal/module/book/biz"`。在 `httpError` 原有的 `if errors.Is(err, biz.ErrNotFound)` 之前加上这段。

   ```go
   if errors.Is(err, bookbiz.ErrNotFound) {
       return mhttpx.NotFound(mlang.T(ctx, "Book not found"))
   }
   ```

   在 `cmdError` 已有的 `switch` 中，把下面这个分支放在 `case errors.Is(err, biz.ErrNotFound):` 前面。

   ```go
   case errors.Is(err, bookbiz.ErrNotFound):
       return errors.New(mlang.T(ctx, "Book not found"))
   ```

9. 更新翻译。`make lang` 从代码里提取要翻译的文字，在 `internal/module/review/translations/zh-CN.toml` 里加上两条空的译文。把它们填上：

   ```toml
   ["Book not found"]
   other = "图书不存在"

   ["ID of the book reviewed, 0 for none"]
   other = "评论的图书 ID，0 表示不关联"
   ```

10. 执行迁移，再试一下：

    ```bash
    gofmt -w internal/module/review
    make init                                                        # 执行 000003，给 reviews 加列
    go run ./cmd/app review create --name "Must read" --book-id 1    # "book_id": 1
    go run ./cmd/app review create --name "Lost" --book-id 99        # 错误：图书不存在
    go test ./internal/module/review/...
    ```

    启动服务后，HTTP 接口的行为也一样：

    ```bash
    curl -s localhost:8080/reviews --json '{"name":"Lost","book_id":99}'
    # {"type":"about:blank","title":"未找到","status":404,"detail":"图书不存在",...}
    ```

    提交代码前运行 `make check`：它检查格式，运行 vet、golangci-lint 和单元测试（第一次运行时把 golangci-lint 装进 `./bin`）。

## 进一步了解

- **用别的模块时，只用它导出给别人用的东西**：这里用了 `book.NewUsecase`，以及 book 的 `biz.BookUsecase` 和 `biz.ErrNotFound`。要在同一个事务里改别的模块的数据，比如借书时扣库存，见第 4 章。
- **模块要声明什么**：名字、依赖、翻译，以及 `Boot`、`Routes`、`Commands`、`Jobs`、`Consumers`、`Shutdown` 几个回调，见 [app：模块](../../app/README.md#模块)。
- **生成时加功能**：`--with-queue`、`--with-job` 分别在生成时加上消息队列和后台任务，第 3、5 章会讲到。生成的模块不分租户，怎么改成分租户见第 6 章。模块名的写法（`order_item`、`--plural`），以及 `--no-register`、`--dry-run`，见 [drugox 命令行：添加模块和迁移](../../cmd/drugox/README.md#添加模块和迁移)。
- **名称不唯一**：生成的模块不检查重名，要唯一时的写法见 [drugox 命令行：添加模块和迁移](../../cmd/drugox/README.md#添加模块和迁移)。
- **迁移的规则**：文件名怎么起、按数据库分文件、只能往前，见 [mmigrate：迁移文件](../../mmigrate/README.md#迁移文件)。
- **提示语和翻译**：原文用英文写在 `mlang.T` 里，译文放在模块的 `translations/` 目录。项目的 `translations/` 可以覆盖任何一条译文，见 [app：翻译](../../app/README.md#翻译)、[mlang](../../mlang/README.md)。
- **给已有的模块再加一个资源**：`module new` 只生成新模块，不改已有的模块。要在已有的模块里再加一张表和它的增删改查，用 `drugox module resource add <模块> <资源>`，如 `drugox module resource add review review_reply`，见 [drugox 命令行：给已有的模块加一个资源](../../cmd/drugox/README.md#给已有的模块加一个资源)。
- **让 AI 编程助手加功能**：给已有的模块加接口、命令、任务、消息，可以交给 Claude Code、Codex 等 AI 编程助手。生成的项目里，`AGENTS.md`（`CLAUDE.md` 引用了它）是 `docs/agent/` 下各篇说明的索引。说明里的做法是：先用 `module new <实体>_ref --no-register` 生成一个临时的参照模块，照着它改名、把代码移过去，再删掉参照，最后运行 `make check`。所以直接告诉它要做什么就行，比如“给 review 模块加一个后台任务：删除停用超过一年的书评”。写出的代码和 `module new` 生成的分层一样、命名一样。项目不能加的功能（比如项目没有队列）不生成说明，`AGENTS.md` 里会写明不能加。

## 相关概念

- [架构概览：模块内的分层](../architecture.md#模块内的分层)
- [app：模块依赖](../../app/README.md#模块依赖)
- [mmigrate：只能往前](../../mmigrate/README.md#只能往前)

上一章：[第 1 章 安装并运行图书馆](01-run.md) · 下一章：[第 3 章 批量导入：消息队列](03-queue.md)
