# drugox 0.3.x

简体中文 | [English](README.en.md)

drugox 是用于构建模块化 Go 后端服务的应用框架和脚手架。生成项目时按需选择业务库、缓存、消息队列和是否每个租户一个库；默认组合不依赖任何外部服务。业务代码放在模块里，由项目入口显式注册；应用内核负责加载配置、启动模块和在退出时释放资源。

## 快速开始：运行图书示例

需要 Go 1.27 或更高版本（[go.mod](go.mod) 指定工具链 `go1.27.5`）和 C 编译器（SQLite 驱动用 cgo）。可直接从公开的 Go 模块安装最新版脚手架，不用克隆仓库或配置 GitHub 凭据：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
```

确保 Go 的二进制安装目录在 `PATH` 中，然后在想要存放项目的目录运行：

```bash
drugox new library --example lite --mod-path example.com/library
```

脚手架会创建 `library/`，把自身对应的 drugox 版本写入新项目的 `go.mod`（同时固定为 `go tool drugox`），并运行 `go mod tidy`。目标目录必须不存在或为空。

```bash
cd library
make init                       # 执行迁移；可以重复执行，不清空数据
go run ./cmd/app book add --isbn 978-0-13-235088-4 --title "Clean Code"
go run ./cmd/app serve
```

另开一个终端：

```bash
curl -s -H 'Accept-Language: en' localhost:8080/books/1
```

返回图书 1 的 JSON，`isbn` 已去掉连字符：`"isbn":"9780132350884"`。再登记一次同一本书，命令行会报 ISBN 已经登记过。项目的 `README.md` 有这个示例的完整步骤。项目的默认语言是 zh-CN，命令行的提示是中文；要换成英文，改 `config/config.yaml` 的 `lang.default_language`。

## 选择运行能力

`drugox new` 的参数决定项目用什么运行，记在项目的 `.drugox.yaml` 里，之后 `module new` 按它检查能加哪些功能。

| 参数 | 可选值 | 默认 |
| --- | --- | --- |
| `--db` | `sqlite`：单机文件；`mysql`、`postgres`、`sqlserver`、`oracle` | `sqlite` |
| `--cache` | `none`：不缓存；`memory`：进程内；`redis`：多实例共享 | `none` |
| `--queue` | `none`；`database`：消息存在数据库里；`kafka` | `none` |
| `--tenant-dbs` | 加上租户库：每个租户一个库，给多库多租户的模块（`module new --with-tenant-dbs`）用 | 没有租户库 |

每个项目都有一个共享业务库，不分租户和单库多租户（`module new --with-tenant-rows`）的模块的表都在这里。不带 `--example` 时项目里没有业务模块，也没有示例的路由、数据、迁移或队列资源。需要 MySQL、PostgreSQL、SQL Server、Oracle、Redis 或 Kafka 时会生成 `docker-compose.yml`，`make up` 启动它们。PostgreSQL、Oracle 的租户库是同一个库里的 schema；Oracle 和 SQLite 一样要 cgo，运行时还要装 Oracle Instant Client。

## 图书示例

`--example` 在项目里带上一组图书管理模块，每个示例讲一个学习主题，按下表的顺序从基础入门到多租户。每个示例都能从空目录直接运行，缺的能力会自动补上，和示例冲突的参数会报错。运行 `drugox example` 查看列表。

| 示例名称 | 学习主题 | 业务场景 | 业务模块 | 核心能力 |
| --- | --- | --- | --- | --- |
| `lite` | 基础入门 | 图书管理 | 图书管理（`book`） | HTTP、CLI、CRUD、参数校验 |
| `queue` | 异步任务 | 图书管理、批量导入 | 图书管理（`book`）<br>批量导入（`bookimport`） | 异步消费、幂等、重试、死信 |
| `standard` | 事务与并发 | 图书管理、借阅管理 | 图书管理（`book`）<br>借阅管理（`lending`） | 数据库事务、并发控制、缓存一致性 |
| `plus` | 可靠事件 | 图书管理、借阅管理、可借提醒 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | 事务发件箱、事件驱动、失败补偿 |
| `saas` | 多租户 | 多图书馆运营 | 图书管理（`book`）<br>借阅管理（`lending`）<br>可借提醒（`notice`） | 独立数据库、租户识别、资源隔离 |

带队列的示例把 HTTP 服务和消费者分成两个进程：`make run` 不消费消息，另开终端运行 `make consumer`。示例名只表示学习主题，不是项目档位：开自己的项目时用上面的参数选能力。

## 开发业务模块

[drugox 命令行](cmd/drugox/README.md) 负责生成代码；生成项目中的 `cmd/app` 负责运行服务、任务、迁移和消费者。
在**生成项目的根目录**运行：

```bash
go tool drugox module new product
make init
go run ./cmd/app product create --name Desk
```

`module new` 生成 `internal/module/product/`（HTTP 增删改查和分页、命令行、校验、多语言提示和测试），在 `migrations/business/` 加一个建表迁移，并在 `cmd/app/main.go` 的 `Modules` 中注册它。之后改表结构用 `go tool drugox migrate new product <名字>` 新建迁移。

### 加功能：--with-*

用参数在增删改查上加功能，参数可以组合：

| 参数 | 中文名称 | 核心能力 |
| --- | --- | --- |
| `--with-queue` | 消息队列 | 生产者、消费者、重试、死信 |
| `--with-job` | 后台任务 | 任务注册、执行、批量处理 |
| `--with-tenant-rows` | 共享库多租户 | `tenant_id` 数据隔离 |
| `--with-tenant-dbs` | 独立库多租户 | 每个租户独立数据库 |

```bash
go tool drugox module new order --with-queue --with-job --with-tenant-rows
# 也可以用 make module name=order with="queue job tenant"
```

- `--with-queue`：新建记录后把事件发到 topic `order.created`，消费组 `order.audit` 处理它，失败时重试，次数用完进死信 `order.audit.dlq`；这些 topic、生产者和消费组加进 `config/config.yaml` 的队列连接 `main`，原有的配置和注释不动。项目要带着队列（`--queue database` 或 `kafka`）。
- `--with-job`：注册任务 `order:purge_inactive`，每批 500 条删除停用超过 30 天的记录并删掉缓存。用 `go run ./cmd/app job run order:purge_inactive` 执行一次，定时交给 crontab 或 K8s CronJob。
- `--with-tenant-rows`：表在共享业务库里，多一列 `tenant_id`，所有读写都按当前租户过滤。
- `--with-tenant-dbs`：每个租户一个库，表建在每个租户库里，迁移在 `migrations/tenant/`。项目要用 `drugox new --tenant-dbs` 生成。

两个租户参数只能选一个。分租户的模块用请求头 `x-tenant-id` 或命令行的 `--tenant` 指定租户，没有租户时拒绝（HTTP 400）；不分租户的模块不看租户，同一个项目里可以混用。

```bash
make init                                              # 建 orders 表、topic 和消费组
go run ./cmd/app order create --tenant a --name Desk   # 保存后发一条新建事件
go run ./cmd/app queue consumer lag                    # order.audit 的 LAG 是 1：还没有消费
make consumer                                          # 另开终端运行，日志里有 msg="order created" ... id=1
```

收到事件后要做的事写在 `service/event.go` 的 `HandleOrderCreated` 里。事件在记录保存之后才发：发送失败时记录已经保存，请求却报错；两者都要保证时用发件箱，做法见示例 `plus`。

## 开发示例

下面三个例子都从新生成的项目开始，命令在项目根目录运行。改代码的地方只列出要加的内容，其余保持生成时的样子。

### 在不同的项目里加模块

`module new` 的命令在哪种项目里都一样，迁移的写法由项目的 `.drugox.yaml` 决定：

| 项目 | 生成项目 | 新模块的迁移 | 试用时注意 |
| --- | --- | --- | --- |
| SQLite（默认） | `drugox new shop -m example.com/shop` | `migrations/business/000001_<日期>_create_products.product.sqlite.sql` | 直接 `make init` |
| MySQL | `drugox new shop -m example.com/shop --db mysql --cache redis` | `migrations/business/000001_<日期>_create_products.product.mysql.sql` | 先 `cp .env.example .env`、`make up`，再 `make init` |
| PostgreSQL、SQL Server、Oracle | `drugox new shop -m example.com/shop --db postgres`（或 `sqlserver`、`oracle`） | `migrations/business/000001_<日期>_create_products.product.postgres.sql`（或 `.sqlserver.sql`、`.oracle.sql`） | 同 MySQL；Oracle 要先装 Oracle Instant Client |
| 有租户库 | `drugox new saas -m example.com/saas --tenant-dbs` | 带 `--with-tenant-dbs` 的模块在 `migrations/tenant/`，`make init` 在每个租户的库里建表；其他模块在 `migrations/business/` | 分租户的模块命令行加 `--tenant <租户>`，HTTP 加请求头 `x-tenant-id` |
| 图书示例 | `drugox new library -m example.com/library --example lite` | `migrations/business/000002_<日期>_create_authors.author.sqlite.sql`，序号接在 `book` 的迁移后面 | 和 SQLite 一样 |

两种多租户都能让每个租户只看到自己的数据：

```bash
# 共享库多租户：任何项目都能用
go tool drugox module new product --with-tenant-rows
make init                                               # products 表多一列 tenant_id
go run ./cmd/app product create --tenant a --name Desk
go run ./cmd/app product list --tenant b                # "total": 0：租户 b 看不到租户 a 的数据
go run ./cmd/app product list                           # 错误：租户不合法或者没有指定，用 --tenant 指定

# 独立库多租户：项目要有租户库
drugox new saas -m example.com/saas --tenant-dbs
cd saas
go tool drugox module new product --with-tenant-dbs
make init                                               # 在 tenant_a、tenant_b 两个库里都建 products 表
go run ./cmd/app product create --tenant a --name Desk
curl -s -H 'x-tenant-id: a' localhost:8080/products/1   # make run 运行时
```

模块名、注册和配置的几种写法：

```bash
go tool drugox module new order_item                            # 多个单词用下划线：表和路由是 order_items
go tool drugox module new person --plural people                # 不规则的复数：表和路由是 people
go tool drugox module new audit --no-register                   # 不改 main.go，只打印要加的 import 和 audit.Module()
go tool drugox module new order --with-queue --no-save-config   # 不改 config/config.yaml，只打印要加的队列配置
go tool drugox module new order --with-queue --dry-run          # 什么都不改，只打印会生成的文件和会做的修改
```

### 给已有的模块加消息队列

新模块直接用 `--with-queue`，见上面的“开发业务模块”。下面是给已经生成的模块自己加的做法，也能看清 `--with-queue` 做了哪些事；交给 AI 编程助手做见下一节。

例子：新建 product 后发一条消息到 topic `product.created`，消费组 `product.audit` 收到后写一行日志。按下面几步加。

生成项目时带上队列，再生成模块：

```bash
drugox new shop -m example.com/shop --queue database   # 或者 --queue kafka
cd shop
go tool drugox module new product
```

**1. 声明 topic、生产者和消费组。** 写在 `config/config.yaml` 的 `queue` 段、连接 `main` 下面，和 `connection:` 同一级：

```yaml
    topics:
      - name: product.created
        partitions: 1
        retention: 168h
    producers:
      - name: product                # 代码里用这个名字取生产者
        delivery_timeout: 5s
    consumers:
      - group_id: product.audit      # 每个消费组都要有模块在代码里注册处理函数
        topics: [product.created]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 3                  # 处理函数返回错误时一共处理 3 次
        backoff: 1s
        on_exhausted: drop           # 次数用完就丢弃；要留下来以后重放，用 dead_letter，见示例 queue
```

用 Kafka 时，生产者还要写 `acks`、`enable_idempotence`、`compression_type`，可以照着 `--example queue --queue kafka` 生成的配置写。

**2. 在 service 里留一个新建后的回调。** `internal/module/product/service/product.go`：

```go
type ProductService struct {
	uc *biz.ProductUsecase
	// Created 不为 nil 时在新建成功后调用；它返回错误时 CreateProduct 也返回错误，但记录已经保存了
	Created func(ctx context.Context, p Product) error
}

// CreateProduct 的最后几行改成：
	reply := &CreateProductReply{Product: toProduct(p)}
	if s.Created != nil {
		if err := s.Created(ctx, reply.Product); err != nil {
			return nil, err
		}
	}
	return reply, nil
```

**3. 在模块里发送和消费。** `internal/module/product/module.go`，要导入 `encoding/json`、`strconv` 和 `github.com/qq1060656096/drugox/mqueue`：

```go
		Boot: func(_ context.Context, a *app.App) error {
			// ……生成的代码，创建 svc 之后加：
			producer, err := a.Queue.MustConnection("main").Producer("product")
			if err != nil {
				return err
			}
			svc.Created = func(ctx context.Context, p service.Product) error {
				value, err := json.Marshal(p)
				if err != nil {
					return err
				}
				_, err = producer.Send(ctx, "product.created", mqueue.Message{Key: strconv.FormatUint(p.ID, 10), Value: value})
				return err
			}
			return nil
		},
		// 在 app.Module 里加 Consumers：
		Consumers: func(a *app.App) {
			log := a.Log.Channel("product")
			a.Queue.MustConnection("main").MustConsumer("product.audit", func(ctx context.Context, msg mqueue.TopicMessage) error {
				log.InfoContext(ctx, "product created", "key", msg.Key, "value", string(msg.Value))
				return nil
			})
		},
```

**4. 运行。**

```bash
make init                                     # 建 products 表、topic product.created 和消费组 product.audit
go run ./cmd/app product create --name Desk   # 保存后发一条消息
go run ./cmd/app queue consumer lag           # product.audit 的 LAG 是 1：还没有消费
make consumer                                 # 另开终端运行，日志里有一行 msg="product created" ... key=1
```

消息在记录保存之后才发送：发送失败时，记录已经保存，请求却报错。要保证写库和发消息都不丢，用发件箱，做法见示例 `plus`。

### 让 AI 编程助手给已有的模块加功能

`module new` 只生成新模块，不改已有的模块。给已有的模块加 HTTP 接口、命令行子命令、后台任务、消息，或者在模块里再加一个资源（新表的增删改查），交给 AI 编程助手（Claude Code、Codex 等）做。生成的项目里有给它看的说明：

| 文件 | 内容 |
| --- | --- |
| `docs/agent/module-reference.md` | 公共步骤：看清目标模块的租户方式，用 `go tool drugox module new <实体>_ref --no-register` 生成临时的参照模块，照着改名、移代码，删掉参照，`make check` |
| `docs/agent/module-http.md`、`module-cmd.md`、`module-job.md`、`module-queue.md`、`module-crud.md` | 每项功能：生成参照的参数、要移哪些部分、哪些要按业务写 |

`AGENTS.md` 里有这些说明的索引（`CLAUDE.md` 引用了它），所以直接说要做什么就行，例如：

```text
给 order 模块加一个后台任务：关闭下单超过 30 分钟还没付款的订单
给 order 模块加订单行 order_item，字段有 product_id、quantity、price
```

参照由项目依赖的那个 drugox 版本生成，所以写出的代码和 `module new` 生成的一样分层、一样命名，数据库和租户方式也和项目一致。

### 新模块调用 book 模块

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

## 组件文档

| 要做什么 | 从哪里看起 |
| --- | --- |
| 注册模块、安排启动和关闭顺序、运行一次性任务 | [app](app/README.md)、[mjob](mjob/README.md) |
| 编写 HTTP 接口、校验输入、翻译响应 | [mhttpx](mhttpx/README.md)、[mvalid](mvalid/README.md)、[mlang](mlang/README.md) |
| 加载配置和环境变量、按通道记录日志 | [mconfig](mconfig/README.md)、[mlog](mlog/README.md) |
| 管理数据库连接、按数据库分组执行 SQL 迁移 | [mdb](mdb/README.md)、[mmigrate](mmigrate/README.md) |
| 连接 Redis、使用进程内或 Redis 缓存 | [mredis](mredis/README.md)、[mcache](mcache/README.md) |
| 发布消息、运行消费者、处理重试和死信 | [mqueue](mqueue/README.md) |
| 识别请求中的租户 ID、按租户选择业务库 | [mtenant](mtenant/)、示例 `saas` |
| 修改脚手架的项目骨架、模块样板和示例 | [templates](templates/README.md) |

## 许可证

[Apache License 2.0](LICENSE)
