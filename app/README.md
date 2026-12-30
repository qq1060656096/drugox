# app

`app` 包是 drugox 的应用内核：按配置按需创建组件（日志、翻译、数据库、Redis、缓存、消息队列），装配路由和中间件，按顺序启动、关闭模块，并提供命令行（`serve`、`lang extract`、`config check`、`module list`、`route list`、`job list`、`job run`、`migrate status`、`migrate up`、`queue status`、`queue topic list`、`queue topic create`、`queue consumer list`、`queue consumer lag`、`queue consumer run`、`queue dead-letter list`、`queue dead-letter show`、`queue dead-letter replay`、`queue dead-letter skip`、`version`）。

```go
import "github.com/qq1060656096/drugox/app"
```

项目的 `main.go` 只调用 `Main`，模块显式传入，项目的数据库迁移用 `Migrations` 传入：

```go
func main() {
	app.Main(app.Options{
		Modules:    []app.Module{article.Module(), user.Module()},
		Migrations: migrations.FS,
	})
}
```

业务代码最常用的是这几个：

| 名称 | 用途 |
| --- | --- |
| `Main(opts)` | 执行命令行，`main.go` 里调用 |
| `Options` | 注册的模块（`Modules`）、全局中间件（`Middlewares`）、项目的迁移目录（`Migrations`）、挂哪些自带命令（`BuiltinCommands`）等 |
| `Module` | 声明一个模块：名字、依赖、翻译、启动、路由、关闭、命令、任务、消费者 |
| `App` | 模块在 `Boot`、`Routes` 里拿到它，取 `DB`、`Cache`、`Queue`、`Log` 等组件 |
| `New`、`Boot`、`Handler`、`Shutdown` | 不经过命令行使用内核，主要用于测试 |

本包把 mconfig、mlog、mlang、mhttpx、mtenant、mdb、mmigrate、mjob、mredis、mcache、mqueue 这几个包接在一起，组件本身的用法见各包的文档。本包不做模块自动发现、钩子和事件、自动启用依赖的模块、运行时启用或卸载模块，见[不做的事](#不做的事)。

## 特点

- **`main.go` 只调用 `Main`**：模块显式写在 `Options.Modules` 里，注册顺序就是启动顺序，没有扫描目录、注册表或 `init()` 副作用。
- **组件按配置创建**：没配 `database` 段就没有数据库（`a.DB` 为 nil），Redis、缓存、队列同理；只用到日志和翻译的服务不用准备数据库。
- **配置写错就启动失败**：顶层段名只能是核心段或模块名，拼错的段名、各段的校验错误一次全部报出来，不会带着默认值悄悄启动。
- **顺序固定**：模块按注册顺序 `Boot`、注册路由，按倒序 `Shutdown`；`Boot` 失败时只关闭已经启动的模块，组件按创建的倒序关闭。
- **每个模块一个路由分组**：模块在自己的分组上 `Use` 的中间件不影响其他模块；404、405 和租户识别失败都是 RFC 9457 的 problem JSON，提示语按请求的语言翻译。
- **翻译可以逐层覆盖**：按 mhttpx → mvalid → app → 模块 → 项目 `translations/` 的顺序加载，项目可以改框架和模块的任何一条译文。
- **命令行开箱即用**：优雅关闭、提取翻译、检查配置（敏感值打码）、列出模块和路由、执行定时任务、执行数据库迁移、运行队列的消费者、打印版本，模块也能加自己的子命令。
- **迁移是项目级的**：项目的迁移放在一个迁移目录里，每个分组一条序号线，跨模块的改动按建的先后执行。

## 快速开始

目录结构，所有路径都相对于项目根目录，命令也在项目根目录下执行：

```text
shop/
├── cmd/shop/main.go
├── config/config.yaml
├── .env                                  # 可选，不存在时忽略
├── translations/                         # 可选，项目级翻译，最后加载
└── internal/module/article/
    ├── module.go
    └── translations/zh-CN.toml
```

`config/config.yaml`：

```yaml
app:
  name: shop
  env: dev
http:
  addr: "127.0.0.1:8080"
log:
  level: info
  outputs:
    - driver: console
lang:
  default_language: en
  languages: [en, zh-CN]
article:                     # 模块自己的配置段，段名是模块名
  page_size: 20
```

`internal/module/article/module.go`：

```go
package article

//go:embed translations
var files embed.FS

type Config struct {
	PageSize int `mapstructure:"page_size"`
}

func Module() app.Module {
	translations, _ := fs.Sub(files, "translations")
	var cfg Config
	return app.Module{
		Name:         "article",
		Translations: translations,
		Boot: func(ctx context.Context, a *app.App) error {
			if err := a.Config.Decode("article", &cfg); err != nil {
				return err
			}
			a.Log.Channel("article").InfoContext(ctx, "article module booted", "page_size", cfg.PageSize)
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Get("/articles/{id}", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
				if chi.URLParam(r, "id") != "1" {
					return mhttpx.NotFound(mlang.T(r.Context(), "Article not found"))
				}
				return mhttpx.WriteJSON(w, http.StatusOK, map[string]any{"id": 1, "title": "Hello"})
			}))
		},
	}
}
```

`internal/module/article/translations/zh-CN.toml`：

```toml
["Article not found"]
other = "文章不存在"
```

`cmd/shop/main.go`：

```go
package main

import (
	"github.com/qq1060656096/drugox/app"

	"example.com/shop/internal/module/article"
)

func main() { app.Main(app.Options{Modules: []app.Module{article.Module()}}) }
```

启动，按 Ctrl+C 优雅关闭：

```text
$ go run ./cmd/shop serve
time=2026-12-10T23:44:56.006+08:00 level=INFO msg="article module booted" channel=article page_size=20
time=2026-12-10T23:44:56.006+08:00 level=INFO msg="http server started" channel=http addr=127.0.0.1:8080
```

```text
$ curl localhost:8080/articles/1
{"id":1,"title":"Hello"}

$ curl -H 'Accept-Language: zh-CN' localhost:8080/articles/2
{"type":"about:blank","title":"未找到","status":404,"detail":"文章不存在","instance":"/articles/2","request_id":"AIXPG2J3SRZYCQPSGROZDKBVTY"}

$ curl localhost:8080/healthz
{"status":"ok","checks":{}}
```

没有的路由、不支持的方法也返回 problem JSON，见 [404 和 405](#404-和-405)。

每个请求一条访问日志：

```text
time=2026-12-10T23:44:56.023+08:00 level=INFO msg="http request" channel=http method=GET path=/articles/2 status=404 bytes=149 duration=62.917µs request_id=AIXPG2J3SRZYCQPSGROZDKBVTY
```

## 模块

模块是一块独立的业务功能，用一个 `Module` 结构体声明，除 `Name` 外都可选：

| 字段 | 说明 |
| --- | --- |
| `Name` | 模块名，见下面的规则。同时是建议的日志通道名（`a.Log.Channel(Name)`）和模块配置段名（`a.Config.Decode(Name, &cfg)`） |
| `Requires []string` | 依赖的模块名，见[模块依赖](#模块依赖) |
| `Translations fs.FS` | 模块的 translations 目录，根目录下直接是 `<语言>.toml`，格式见 [mlang](../mlang/README.md#翻译文件)。用 embed 时先 `fs.Sub` 到 translations 目录 |
| `Boot func(ctx, a) error` | 启动时组装服务：取 `a.DB`、`a.Redis`、`a.Cache`、`a.Log` 等，返回错误时启动失败。执行命令和任务时也会调用，不要在这里监听端口，见[同时跑别的服务](#同时跑别的服务) |
| `CheckConfig func(a) error` | 检查本模块的配置段，`config check` 用它，见[模块配置](#模块配置) |
| `Routes func(r, a)` | 所有模块 `Boot` 之后注册路由。`r` 是这个模块独立的路由分组，在 `r` 上 `Use` 的中间件只作用于本模块 |
| `Shutdown func(ctx) error` | 关闭时释放 `Boot` 里申请的资源，按注册顺序的倒序调用，只调用 `Boot` 成功的模块 |
| `Commands func(lctx, a) []*cobra.Command` | 模块自己的子命令，挂到根命令下，见[模块命令](#模块命令) |
| `Jobs func(a) []mjob.Job` | 模块的任务，跑完就结束，由系统定时任务调用 `job run` 执行，见[模块任务](#模块任务) |
| `Consumers func(a) []Consumer` | 模块的消费者：配置里的消费组和处理它的函数，由 `queue consumer run` 在常驻进程里运行，见[模块消费者](#模块消费者) |

模块显式写在 `Options.Modules` 里传给 `Main`，不做自动发现。一个模块依赖另一个模块时，在 `Requires` 里写上它，并把它注册在前面。模块不带数据库迁移，迁移是项目级的，见[数据库迁移](#数据库迁移)。

### 模块名

- 小写字母开头，只包含小写字母、数字、下划线，最长 64 个字符；
- 不能和核心配置段重名：`app`、`http`、`log`、`lang`、`tenant`、`database`、`redis`、`cache`、`queue`；
- 不能重复。

不合法时 `New` 返回 `ErrInvalidModule`，所有模块的错误一次返回：

```text
app: invalid module: modules[0] name "Article", must match [a-z][a-z0-9_]* and be at most 64 characters
app: invalid module: modules[1] name "cache" is a core config section
app: invalid module: modules[3] duplicate module name "user", first registered at modules[2]
```

64 和迁移文件名里模块名的最大长度、迁移记录表 `mmigrate_applied` 的 `module` 列宽度一致，见[数据库迁移](#数据库迁移)。

### 模块依赖

模块用到另一个模块时，在 `Requires` 里写上被依赖的模块名：

```go
app.Module{
	Name:     "order_item",
	Requires: []string{"order"},
	// ...
}
```

`New` 检查每个模块 `Requires` 里的模块都已注册，并且排在它前面，这样被依赖的模块先 `Boot`、后 `Shutdown`。不满足时返回 `ErrUnmetRequirement`，和模块名的错误一起一次返回：

```text
app: unmet module requirement: module order_item requires order, which is not registered; register order before order_item
app: unmet module requirement: module order_item requires order, which is registered after it; register order before order_item
app: unmet module requirement: module order requires itself
```

- 只检查，不会自动加入模块或调整顺序：用到哪些模块、按什么顺序启动，都以 `main.go` 为准。
- 只写直接依赖的模块，依赖的依赖由那个模块自己声明。
- 两个模块互相依赖时，不可能都排在对方前面，会报 `registered after it`。

### 模块配置

模块的配置写在和模块同名的顶层段里，模块在 `Boot` 里自己解码、校验，app 只检查段名：

```yaml
article:
  page_size: 20
```

```go
Boot: func(ctx context.Context, a *app.App) error {
	cfg := Config{PageSize: 10} // 默认值
	if err := a.Config.Decode("article", &cfg); err != nil {
		return err
	}
	return cfg.Validate() // 返回错误时启动失败
},
```

段不存在时 `Decode` 保持 `cfg` 不变，所以先填默认值再解码。解码是严格的，段里有 `Config` 没有的字段时报错，见 [mconfig](../mconfig/README.md#解码)。

`config check` 不启动应用，不会执行 `Boot`。要让它也查出这个段的问题，把读配置、检查配置写成一个函数，`Boot` 和 `CheckConfig` 都用它：

```go
func loadConfig(a *app.App) (Config, error) {
	cfg := Config{PageSize: 10}
	if err := a.Config.Decode("article", &cfg); err != nil {
		return Config{}, err
	}
	return cfg, cfg.Validate()
}

// Module() 返回的 app.Module 里：
CheckConfig: func(a *app.App) error {
	_, err := loadConfig(a)
	return err
},
```

`CheckConfig` 拿到的 `a` 只有 `Name`、`Env`、`Config`、`Modules`，数据库、日志等组件都是 nil，只检查配置本身，不连任何服务。按运行环境区分的检查（如 `prod` 下不许用开发密钥）也可以写在里面。

### 路由分组

每个模块的 `Routes` 拿到 `a.Router` 的一个独立分组，分组已经带上公共中间件（配了 `tenant` 段时还有租户中间件）：

```go
Routes: func(r chi.Router, a *app.App) {
	r.Use(mhttpx.Authenticate(auth)) // 只作用于本模块的路由
	r.Get("/articles/{id}", mhttpx.Handle(h.get))
	r.Route("/admin/articles", func(r chi.Router) {
		r.Use(mhttpx.RequireAuth)
		r.Post("/", mhttpx.Handle(h.create))
	})
},
```

分组只隔离中间件，不隔离路径：两个模块注册了同一个方法和路径时，后注册的生效。路径前缀由模块自己决定。

页面、图片这些静态文件也在 `Routes` 里挂，用 `mhttpx.Static`，见 [mhttpx 的静态文件](../mhttpx/README.md#静态文件)。

### 默认库和事务

配置 `database.default.default` 后，`app` 在模块 Boot、HTTP、命令、定时任务和队列消费者入口绑定 `mdb.Default`。需要事务时，`service` 调用 `mdb.Default.Transaction(ctx, fn)`，`biz` 传递回调的子上下文。`data` 用 `db, err := mdb.Default.DB(ctx)` 取得当前会话或事务。其他库由模块自己绑定，见下一节；缺少绑定时返回 `mdb.ErrDatabaseNotFound`（`mdb: database not bound`）。详见 [mdb](../mdb/README.md#默认库和上下文)。

### 用第二个数据库

`app` 只绑定默认库。模块用别的库时声明一个角色，在 HTTP、命令、任务、消费者四个入口各绑定一次。下面把 `drugox module new stat --with-queue --with-job` 生成的模块改成用报表库，项目的模块路径是 `myapp`。

先加连接，再把模块的迁移从 `migrations/default/` 移到 `migrations/report/`，序号从 `000001` 开始（`migrations/default/` 空了就删掉，空目录编译不过）。`migrate up` 会执行所有分组。

```yaml
database:
  default:
    default: { driver: mysql, dsn: "${DB_DSN}" }
  report:
    default: { driver: mysql, dsn: "${DB_REPORT_DSN}" }
```

角色放在 `internal/infra/idb`，`service` 和 `data` 都用它：把生成的 `mdb.Default.Transaction(ctx, fn)` 改成 `idb.Report.Transaction(ctx, fn)`，`mdb.Default.DB(ctx)` 改成 `idb.Report.DB(ctx)`。

```go
package idb

import "github.com/qq1060656096/drugox/mdb"

// Report 是报表库，对应配置里的 database.report.default。
const Report mdb.Database = "report"
```

`module.go` 在 `Boot` 里取连接，各个入口用 `bind` 绑定：

```go
func Module() app.Module {
	tr, _ := fs.Sub(translations, "translations")
	var (
		svc    *service.StatService
		report *gorm.DB // 报表库的连接池，Boot 时取得
	)
	// bind 在 ctx 里绑定报表库；默认库仍由 app 绑定，两个库可以同时用
	bind := func(ctx context.Context) context.Context { return idb.Report.WithDB(ctx, report) }
	return app.Module{
		Name:         "stat",
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil || a.Queue == nil {
				return errors.New("stat: database and queue must be configured (see config/config.yaml)")
			}
			p, err := a.Queue.MustConnection(connection).Producer(producer)
			if err != nil {
				return err
			}
			conn, err := a.DB.Conn("report", "default") // 没有配置时启动失败
			if err != nil {
				return err
			}
			report = conn.DB()
			uc := biz.NewStatUsecase(data.NewStatRepo())
			svc = service.NewStatService(uc, service.WithEvents(p, topicCreated))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) {
			r.Use(func(next http.Handler) http.Handler { // 只作用于本模块的路由
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					next.ServeHTTP(w, r.WithContext(bind(r.Context())))
				})
			})
			entry.NewHTTP(svc).Routes(r)
		},
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(lctx, bind, func() *service.StatService { return svc })}
		},
		Consumers: func(a *app.App) []app.Consumer {
			c := entry.NewConsumer(a.Log.Channel("stat"), func() *service.StatService { return svc })
			return []app.Consumer{
				{Connection: connection, GroupID: groupAudit, Handler: func(ctx context.Context, msg mqueue.TopicMessage) error {
					return c.StatCreated(bind(ctx), msg)
				}},
			}
		},
		Jobs: func(a *app.App) []mjob.Job {
			return []mjob.Job{{
				Name:        "purge_inactive",
				Description: "Delete the records that have been inactive for more than 30 days, in batches",
				Run: func(ctx context.Context) error {
					_, err := svc.PurgeInactiveStats(bind(ctx))
					return err
				},
			}}
		},
	}
}
```

命令在 `RunE` 里绑定：给 `entry.Command` 加一个参数 `bind func(context.Context) context.Context`，各子命令的 `ctx := cmd.Context()` 改成 `ctx := bind(cmd.Context())`。不能放在 `PersistentPreRun` 里，那时应用还没有 Boot，`report` 是 nil。`Boot` 里要读写报表库时，同样先取到 `report`，再用 `bind(ctx)`。

测试也要自己绑定。`idbtest.Open` 只执行 `default` 分组的迁移，在 `internal/infra/idbtest` 里加一个建报表库的函数：

```go
// OpenReport 建一个临时的报表库，执行 migrations/report/ 里的迁移。
func OpenReport(tb testing.TB) *gorm.DB {
	tb.Helper()
	dbs, err := mdb.New(tb.Context(), mdb.Config{"report": {"default": Conn(tb, "report")}})
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, dbs.Close()) })
	require.NoError(tb, mmigrate.New(dbs, migrations.FS).Up(tb.Context(), mmigrate.Filter{Group: "report"}))
	return dbs.MustConn("report", "default").DB()
}
```

- 用真实仓储的测试：`ctx := idb.Report.WithDB(t.Context(), idbtest.OpenReport(t))`。
- 用内存仓储的测试：生成的 `idbtest.Memory`、`idbtest.MemoryMiddleware` 绑定的是默认库，换成 `idb.Report.WithDB(ctx, idbtest.MemoryDB(t))`。HTTP 测试在调用路由前绑定到请求的上下文，命令测试把同样的 `bind` 传给 `entry.Command`。

两个库的事务互相独立：`idb.Report.Transaction` 失败时，回调里对默认库的写入不会回滚。只读一个库、也不需要跨仓储事务时，可以不声明角色，把 `conn.DB()` 交给仓储，每次用 `db.WithContext(ctx)` 查询。

### 模块命令

`Commands` 返回的命令挂到根命令下，可以带子命令：

```go
Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
	reindex := &cobra.Command{
		Use:   "reindex",
		Short: mlang.T(lctx, "Rebuild the article search index"),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := mdb.Default.DB(cmd.Context())
			if err != nil { return err }
			return rebuild(cmd.Context(), db)
		},
	}
	parent := &cobra.Command{Use: "article", Short: mlang.T(lctx, "Article tools")}
	parent.AddCommand(reindex)
	return []*cobra.Command{parent}
},
```

```bash
go run ./cmd/shop article reindex
```

- 帮助文字（`Short`、`Long`、参数说明）用 `mlang.T(lctx, ...)` 翻译：`lctx` 的语言和自带命令一样是[命令行的语言](#命令行的语言)，模块和项目 `translations/` 里的译文都能用，`lang extract` 会提取这些文字。
- 构造命令时 `a` 还没有初始化，只能在命令的 `Run`、`RunE` 里使用 `a`。
- 结果写到 `cmd.OutOrStdout()`：执行命令时控制台日志写到标准错误，不会混进结果，见[命令的输出和日志](#命令的输出和日志)。
- 执行命令时先 `New` 并 `Boot`（调用所有模块的 `Boot` 和 `Routes`，但不启动 HTTP），命令结束后用 `http.shutdown_timeout` 调用 `Shutdown`。`Boot` 失败时不执行命令，返回错误。
- 执行时 `cmd.Context()` 里已经放好 `a.Lang`，`mlang.T(cmd.Context(), ...)` 按 `lang.default_language` 翻译。
- 子命令同样处理；只用来分组、没有 `Run` 的父命令不初始化 `a`。
- 和内置命令（`serve`、`lang`、`config`、`module`、`route`、`job`、`migrate`、`queue`、`version`）或其他模块的命令重名时，`Command`、`Main` panic；用 [`BuiltinCommands`](#只挂需要的自带命令) 没挂的内置命令也算。只有 `completion` 可以由模块自己提供，这时不再加 cobra 的。

### 模块任务

`Jobs` 返回模块的任务（[mjob](../mjob/README.md) 的 `Job`）。任务跑完就结束，不常驻，由系统定时任务（crontab、K8s CronJob）调用 `job run <模块名>:<任务名>` 执行：

```go
Jobs: func(a *app.App) []mjob.Job {
	return []mjob.Job{{
		Name:        "clean_drafts", // 完整的任务名是 article:clean_drafts
		Description: "Delete drafts not updated for 30 days",
		Run: func(ctx context.Context) error {
			return cleanDrafts(ctx) // 执行时 a 已经 New 并 Boot
		},
	}}
},
```

```text
0 3 * * * cd /srv/shop && ./shop job run article:clean_drafts
```

- 和 `Commands` 一样，构造任务时 `a` 还没有初始化，只能在任务的 `Run` 里使用 `a`。
- 任务名小写字母开头，只包含小写字母、数字、下划线，不用带模块名，在本模块里不重复即可；完整的任务名是 `<模块名>:<任务名>`，`job list`、`job run` 和日志里都用它。名字不合法或在模块里重名时 `Command`、`Main` panic。
- 不做调度、加锁、重试、超时：执行时间写在系统定时任务里；不能同时执行几份的任务由 `Run` 自己加锁。见 [mjob](../mjob/README.md#不做的事)。
- 任务不接收参数，要参数的写成[模块命令](#模块命令)。

### 模块消费者

`Consumers` 返回模块的消费者（`app.Consumer`）：连接名、消费组 ID 和处理函数（[mqueue](../mqueue/README.md) 的 `Handler`），由 app 注册到各自的连接上。发送消息用 `a.Queue` 上的生产者，消费者在 `queue consumer run` 常驻进程里运行：

```go
func Module() app.Module {
	var svc *service
	return app.Module{
		Name: "order",
		Boot: func(ctx context.Context, a *app.App) error {
			q := a.Queue.MustConnection("main")
			svc = newService(q.MustProducer("order")) // 发送用的生产者
			return nil
		},
		Consumers: func(*app.App) []app.Consumer {
			return []app.Consumer{
				// 处理函数执行时已经 Boot；同一条消息可能处理多次，必须能重复执行
				{Connection: "main", GroupID: "order.mail", Handler: func(ctx context.Context, msg mqueue.TopicMessage) error {
					return svc.sendEmail(ctx, msg)
				}},
			}
		},
	}
}
```

- 代码只给 `group_id` 和处理函数，订阅的 topic、超时、重试、死信都写在配置的 `queue[<连接>].consumers` 里，配置的写法见 [mqueue](../mqueue/README.md#配置)。
- 配置里的消费组和模块返回的一一对应：连接名或 `group_id` 不在配置里、同一个消费组返回两次、处理函数为 nil，`New` 返回 `app: module <模块>: ...`；配置里有而没有模块返回的，`New` 也报错。这些错误一次全部报出来。
- 要给某个消费者加限流、去重、计时等，用 `func(mqueue.Handler) mqueue.Handler` 形式的函数包一层：`Handler: limit(c.OrderCreated)`，和 HTTP 中间件的写法一样。
- 生成的模块把处理函数写在 `entry/consumer.go` 的 `Consumer` 上，每个消费组一个方法：解码消息、调用 service，把再试也不会成功的错误包成 `mqueue.Permanent`；`module.go` 里只列出哪个消费组交给哪个方法。
- 和 `Commands` 一样，`New` 创建队列时调用 `Consumers`，这时日志、数据库等组件已经创建，还没有 `Boot`；处理函数执行时 `a` 已经 `Boot`，所以用到 `Boot` 里创建的服务时，在处理函数里再取。有模块设了 `Consumers` 时必须配 `queue` 段。
- `serve` 不运行消费者：HTTP 服务和消费者分开部署、分开扩容，消费者用 `queue consumer run` 运行，见 [queue 命令](#queue-命令)。

## 数据库迁移

迁移是项目级的：项目的迁移都放在一个迁移目录里，用 `Options.Migrations` 传入。每个子目录是 `database` 配置里的一个分组，每个分组一条序号线，各模块的迁移按建的先后排在同一条线上，文件名里写上属于哪个模块。文件名、按数据库分文件、一个文件里写多条语句的规则见 [mmigrate](../mmigrate/README.md)。

```text
migrations/
├── embed.go
└── default/
    ├── 000001_20261210_create_users.user._.sql
    ├── 000002_20261211_create_articles.article._.sql
    └── 000003_20261212_add_articles_slug.article._.sql
```

`embed.go` 把迁移嵌入程序，`main.go` 里传给 `Main`：

```go
// Package migrations 是项目的数据库迁移。
package migrations

import "embed"

// FS 是嵌入程序的迁移文件，根目录下每个子目录是一个分组。
//
//go:embed */*.sql
var FS embed.FS
```

```go
func main() {
	app.Main(app.Options{
		Modules:    []app.Module{user.Module(), article.Module()},
		Migrations: migrations.FS,
	})
}
```

- 新的迁移文件用 `drugox migrate new <模块> <名字>` 生成：序号是分组里最大的序号加 1，日期是当天（本地日期）。
- 迁移由 [`migrate up`](#migrate-status-和-migrate-up) 执行，`serve` 启动时不执行。
- 同一个分组里按序号执行，跨模块的改动也按建的先后执行：先建 `users` 表的迁移序号小，就先执行。
- 文件名里的模块只是标签，写进记录表和日志，不影响执行，也不要求模块已注册；模块改名、删掉后，它执行过的迁移照样留着。
- 迁移只能往前，没有回退：已经执行过的迁移不改不删，要撤销改动就新增一个迁移。

## 生命周期

| 阶段 | 做什么 |
| --- | --- |
| `New` | 读取配置 → 检查顶层段名 → 解码并一次校验所有段 → 创建 mlog → 创建 mlang 并加载翻译 → 按需创建 mdb、mredis、mcache → 按需创建 mqueue，调用模块的 `Consumers` 注册消费者，检查配置里的消费组都注册了 → 装配路由 |
| `Boot` | Ping 数据库和 Redis → 按注册顺序调用模块 `Boot` → 按注册顺序调用模块 `Routes` |
| `Run` | 在 `http.addr` 上启动 HTTP 服务，阻塞到 ctx 取消或服务出错 |
| `Shutdown` | 优雅关闭 HTTP 服务 → 倒序调用模块 `Shutdown` → 关闭 queue → cache → redis → database → log |

`serve` 命令就是依次调用这四步。不经过命令行时（比如测试）自己调用：

```go
a, err := app.New(ctx, app.Options{
	ConfigFile: "config/config.yaml",
	Modules:    []app.Module{article.Module()},
})
if err != nil {
	return err
}
defer a.Shutdown(context.Background()) // Boot 失败也要调用

if err := a.Boot(ctx); err != nil {
	return err
}
return a.Run(ctx)
```

### New

- `New` 之后、`Boot` 之前就可以使用所有组件。
- 不改 `slog` 的默认 logger：各组件和 HTTP 的日志都用 `a.Log` 的通道，一个进程里 `New` 几个 `App`、关掉哪一个都不影响别的和宿主程序。模块或第三方库里 `slog.Info` 这类全局调用写到默认 logger；要让它们也写进 `log` 段配置的输出，自己调用 `slog.SetDefault(a.Log.Slog())`，这是整个进程的设置，`Shutdown` 不会恢复。
- 中途失败时关闭已经创建的组件，返回的 `*App` 为 nil，不用再调用 `Shutdown`。
- 数据库在 `New` 时就连接（打开连接时会 ping），连不上 `New` 直接返回错误。数据库接受连接却不应答时，每个连接最多等 [`open_timeout`](../mdb/README.md#配置)（默认 10 秒），等待期间 `serve`、`migrate up`、`job run` 等命令收到 SIGINT、SIGTERM 会马上退出。Redis 客户端创建时不连接服务，连不上要到 `Boot` 的 Ping 才发现。创建队列也不连后端、不检查 topic，`queue consumer run` 运行消费者前才检查。

### Boot

- 数据库和 Redis 配了才 Ping，失败返回 `app: ping database: ...`、`app: ping redis: ...`。
- 某个模块的 `Boot` 失败时立即返回，后面的模块不再 `Boot`，所有模块都不注册路由。
- `Boot` 只能调用一次，第二次返回错误。

### Run

- ctx 取消时返回 nil，但服务器还在运行，之后调用 `Shutdown` 优雅关闭。监听失败（`app: listen ...`）或服务出错（`app: serve: ...`）时返回错误。
- 请求的 ctx 继承 ctx 里的值，但不会随 ctx 取消，正在处理的请求由 `Shutdown` 等待完成。
- `Run` 只能调用一次，`Shutdown` 之后也不能再调用。
- `http.Server` 自己的错误日志（如 Accept 出错）写进 `http` 通道，级别是 ERROR。

### Shutdown

- 和 `http.Server.Shutdown` 一样用 ctx 控制等待时间：ctx 到期时强制关闭剩下的连接。`serve` 用 `http.shutdown_timeout`（默认 30s）。
- 返回时监听的端口已经释放，同一个地址可以马上重新监听（如测试里反复启停）。
- 只调用 `Boot` 成功的模块的 `Shutdown`：模块 B 的 `Boot` 失败时，只关闭 B 之前的模块。
- 某一步出错不影响后面的步骤，所有错误用 `errors.Join` 汇总。
- 多次调用安全，之后的调用返回第一次的结果。

### 长连接怎么退出

`Shutdown` 等正在处理的请求自己结束，不取消请求的 ctx。SSE、长轮询这类一直不结束的处理器不会知道服务要关了：`serve` 等满 `http.shutdown_timeout` 才强制断开，报 `app: shutdown http server: context deadline exceeded`，退出码是 1。让处理器自己监听退出信号，收到后返回：

```go
r.Get("/events", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
	ctx, stop := signal.NotifyContext(r.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// ……取消写期限，写响应头
	for {
		select {
		case <-ctx.Done(): // 客户端断开，或者服务要关了
			return nil
		case e := <-events:
			// ……写一条事件
		}
	}
}))
```

- 和 `serve` 监听的是同样的两个信号，各收各的，互不影响。发信号后处理器马上返回，`serve` 接着正常退出，退出码是 0；浏览器的 `EventSource` 会自动重连到别的实例。
- 完整的 SSE 处理器见 [SSE 和流式响应](../mhttpx/README.md#sse-和流式响应)。
- WebSocket 接管了连接，`Shutdown` 不等它，进程退出时直接断开；要先发关闭帧的也这样监听。

### 同时跑别的服务

gRPC 服务、单独的指标端口这类常驻的东西不要在模块的 `Boot` 里启动。`Boot` 不只在 `serve` 时调用，模块命令、`job run`、`route list`、`queue consumer run` 也会调用：`serve` 占着端口时，它们都会报 `app: boot module article: listen tcp :9090: bind: address already in use`。有两种做法。

**写成模块自己的命令，单独起一个进程**，和 `queue consumer run` 一样部署。gRPC 服务适合这样，可以单独扩容和发布：

```go
Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
	return []*cobra.Command{{
		Use:   "grpc",
		Short: mlang.T(lctx, "Start the gRPC server"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ln, err := net.Listen("tcp", ":9090")
			if err != nil {
				return err
			}
			srv := grpc.NewServer()
			articlepb.RegisterArticleServer(srv, newGRPC(svc)) // svc 是 Boot 里创建的 service
			go func() {
				<-ctx.Done()
				srv.GracefulStop()
			}()
			return srv.Serve(ln) // GracefulStop 之后返回 nil，接着关闭应用
		},
	}}
},
```

```bash
./shop grpc
```

**自己写 `main`，和 HTTP 服务放在一个进程里**。指标端口要和 HTTP 服务同一个进程，适合这样。新建 `cmd/server/main.go`，代替 `serve` 启动；迁移等命令仍然用原来的程序执行：

```go
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) (err error) {
	a, err := app.New(ctx, app.Options{Modules: []app.Module{article.Module()}}) // 和原来的 main 传一样的 Options
	if err != nil {
		return err
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err = errors.Join(err, a.Shutdown(sctx))
	}()
	if err := a.Boot(ctx); err != nil {
		return err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:9100") // 端口被占时直接返回错误
	if err != nil {
		return err
	}
	metrics := &http.Server{Handler: promhttp.Handler()}
	go func() { _ = metrics.Serve(ln) }()
	defer metrics.Close()

	return a.Run(ctx) // 收到信号后返回，再按 defer 的倒序关闭指标端口和应用
}
```

数据库驱动也要在这个 `main` 里导入，见[驱动](#驱动)。

## 配置

配置文件默认是 `config/config.yaml`，`.env` 默认是项目根目录下的 `.env`（不存在时忽略），都可以用命令行的 `--config`、`--env-file` 或 `Options` 改。配置文件里可以写 `${VAR}`、`${VAR:-默认值}`，读取规则见 [mconfig](../mconfig/README.md#环境变量)。

完整的顶层段：

```yaml
app:                          # 必填
  name: shop                  # 必填
  env: dev                    # dev / test / prod，默认 prod
http:                         # 不配时都用默认值
  addr: ":8080"
  read_header_timeout: 10s
  read_timeout: 30s
  write_timeout: 30s
  idle_timeout: 120s
  shutdown_timeout: 30s       # 优雅关闭最多等待的时间，必须大于 0
  request_timeout: 0s         # 大于 0 时给每个请求的 ctx 设置截止时间，建议比 write_timeout 小
log: { ... }                  # mlog.Config；不配输出时打到控制台
lang: { ... }                 # mlang.Config；不配时源语言和默认语言都是 en
tenant: { ... }               # mtenant.Config；配了才挂租户中间件
database: { ... }             # mdb.Config
redis: { ... }                # mredis.Config
cache: { ... }                # mcache.Config；用到 redis 驱动时必须配 redis
queue: [ ... ]                # mqueue.Config，连接的列表；有模块设了 Consumers 时必须配
article: { ... }              # 模块自己的配置段，段名是模块名
```

| 段 | 不配时 | 文档 |
| --- | --- | --- |
| `app` | 报错 `app: section is required` | 本文 |
| `http` | 全部用默认值 | 本文 |
| `log` | 输出到控制台 | [mlog](../mlog/README.md) |
| `lang` | 源语言、默认语言都是 `en`，只支持 `en` | [mlang](../mlang/README.md#配置) |
| `tenant` | 不挂租户中间件 | mtenant 包 |
| `database` | `a.DB` 为 nil，`/readyz` 不检查数据库 | [mdb](../mdb/README.md#配置) |
| `redis` | `a.Redis` 为 nil，`/readyz` 不检查 Redis | mredis 包 |
| `cache` | `a.Cache` 为 nil | [mcache](../mcache/README.md#配置) |
| `queue` | `a.Queue` 为 nil；有模块设了 `Consumers` 时报错 | [mqueue](../mqueue/README.md#配置) |

没有任何值的段（如 `tenant: {}`）视为没配。

`database` 统一按 `mdb.Config` 解码和校验。需要根据登记表决定实际地址的项目可以在 `Options.PrepareConnections` 中从启动列表移除相应的连接，在模块的 `Boot` 中打开。原始配置仍可通过 `a.Config` 读取。`config check` 也会调用这个回调，回调中不要访问数据库。

### http 段

| key | 默认值 | 说明 |
| --- | --- | --- |
| `addr` | `:8080` | 监听地址，必填 |
| `read_header_timeout` | `10s` | 读取请求头的超时时间，0 表示不限制 |
| `read_timeout` | `30s` | 读取整个请求的超时时间，0 表示不限制 |
| `write_timeout` | `30s` | 从读完请求头到写完响应的最长时间，包括处理的时间，0 表示不限制 |
| `idle_timeout` | `120s` | keep-alive 连接的空闲超时时间，0 表示不限制 |
| `shutdown_timeout` | `30s` | 优雅关闭最多等待的时间，必须大于 0 |
| `request_timeout` | `0s` | 大于 0 时用 `mhttpx.Timeout` 给每个请求的 ctx 设置截止时间，0 表示不设置。用 SQL Server 时，网络挂起要靠连接串里的 `connection timeout` 结束等待，见 [mdb：SQL Server](../mdb/README.md#sql-server) |

超时都不能为负。所有段里的时长都要带单位，如 `30s`、`5m`、`24h`；只写数字（`0` 除外）时报错，如 `http.read_timeout: mconfig: duration 30 has no unit, write it with one, such as 30s or 24h`。`database` 段例外：它的时长是整数，单位秒，见 [mdb](../mdb/README.md#配置)。

`write_timeout` 到期时不会取消处理：处理器照常执行到底，写操作可能已经成功，但响应发不出去，客户端收到的是空响应，重试会再写一次。这种请求的访问日志是 WARN 级别，带 `write_timeout_exceeded=true`。所以把 `request_timeout` 设得比 `write_timeout` 小，如 `25s`：到时间先取消请求的 ctx，数据库等调用返回错误，处理器还来得及把 504 发出去。单个请求确实要更久时，两个都调大。

SSE 等一直推送的响应到 `write_timeout` 也会断开，处理器要先取消写期限，见 [SSE 和流式响应](../mhttpx/README.md#sse-和流式响应)。

### 校验

顶层段只能是核心段和模块名，其他段名返回 `ErrUnknownSection`，防止拼错的段被悄悄忽略。段名检查、各段的解码错误和校验错误一次全部返回：

```text
$ go run ./cmd/shop config check
Error: app: unknown config section "artcle"
app.name: required
app.env: invalid env "staging", must be dev, test or prod
http.shutdown_timeout: must be positive
```

各组件段的校验规则见对应包的文档；模块段只检查段名，内容由模块自己校验。

## 路由和中间件

请求经过的中间件，从外到里：

| 顺序 | 中间件 | 作用于 |
| --- | --- | --- |
| 1 | `Options.Middlewares`，见[全局中间件和跨域](#全局中间件和跨域) | 所有请求 |
| 2 | `mhttpx.RequestID` | 所有请求 |
| 3 | `Translator.Middleware`（语言协商） | 所有请求 |
| 4 | `mhttpx.AccessLog`，`http` 通道 | 所有请求 |
| 5 | `mhttpx.Recoverer`，`http` 通道 | 所有请求 |
| 6 | `mhttpx.ErrorLog`，`http` 通道：`mhttpx.WriteError` 记 5xx 用它 | 所有请求 |
| 7 | `mhttpx.Timeout`，`http.request_timeout` > 0 时 | 所有请求 |
| 8 | `mtenant.Middleware`，配了 `tenant` 段时 | 只作用于模块的路由 |
| 9 | 模块在自己的分组上 `Use` 的中间件 | 只作用于本模块的路由 |

语言协商放在 `Recoverer` 前面，panic 返回的 500 也能用协商出的语言。中间件的细节见 [mhttpx](../mhttpx/README.md#中间件) 和 [mlang](../mlang/README.md#语言协商)。

### 全局中间件和跨域

模块里 `Use` 的中间件管不到没有匹配上的请求，跨域的 `OPTIONS` 预检就是这样，会得到 405。这类中间件写在 `Options.Middlewares` 里，它对所有请求生效，包括 404、405 和健康检查。前端和接口不同域、又没有网关统一处理跨域时，用 [go-chi/cors](https://github.com/go-chi/cors)（`go get github.com/go-chi/cors`）：

```go
app.Main(app.Options{
	Modules: []app.Module{article.Module()},
	Middlewares: []func(http.Handler) http.Handler{
		cors.Handler(cors.Options{
			AllowedOrigins: []string{"https://shop.example.com"}, // 前端的地址
			AllowedMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE"},
			AllowedHeaders: []string{"Authorization", "Content-Type"},
			ExposedHeaders: []string{"X-Request-ID"},
			MaxAge:         300, // 浏览器缓存预检结果的秒数
		}),
	},
})
```

```text
$ curl -i -X OPTIONS localhost:8080/articles -H 'Origin: https://shop.example.com' -H 'Access-Control-Request-Method: POST'
HTTP/1.1 200 OK
Access-Control-Allow-Methods: POST
Access-Control-Allow-Origin: https://shop.example.com
Access-Control-Max-Age: 300
```

- 排在前面的在外层，都包在自带的中间件外面。加的响应头因此对 404、405、500 也有效，浏览器才读得到这些错误响应。
- 它们直接写的响应（如预检）不经过自带的中间件：没有 `X-Request-ID`，不记访问日志。它们自己 panic 时不会写成 500 Problem，由 `net/http` 断开连接、在 `http` 通道记 ERROR。
- 要用请求 ID、语言，或者只管一个模块的（如鉴权），在模块的 `Routes` 里用 `r.Use` 加。

### 404 和 405

- 没有匹配的路由返回 404，路径存在但方法不对返回 405，都是 problem JSON，`title` 按请求的语言翻译。
- 405 按 RFC 9110 在 `Allow` 头里列出这个路径支持的方法，如 `Allow: GET, PUT`。
- 模块里用 `r.Route`、`r.Mount` 建的子路由也继承这两个处理器。

### 租户

配了 `tenant` 段时，模块的路由先识别租户：

```yaml
tenant:
  resolvers: [subdomain]           # 按顺序尝试：header、subdomain、query、path，见下面的说明
  required: true                   # 识别不出租户时返回 400
  header: x-tenant-id              # 默认 x-tenant-id，不区分大小写
  base_domain: example.com         # 用了 subdomain 时必填，只写域名，不带协议、端口和通配符
```

- 识别出的租户 ID 放进请求的 ctx（用 `mtenant.ID` 取），同时加到这次请求的日志里（`x-tenant-id`），包括访问日志。
- 面向公网时用 `subdomain` 或 `path` 一种；网关之后、服务之间用 `header`。不要几种混着用：客户端可以用排在前面的方式随意指定租户。
- `required: true` 时识别不出租户返回 400，`detail` 是 `Missing tenant`（中文是“缺少租户”）；识别出的租户 ID 不合法返回 400，`detail` 是 `Invalid tenant ID`（中文是“租户 ID 不合法”）。具体原因只写日志：

```json
{"type":"about:blank","title":"Bad Request","status":400,"detail":"Missing tenant","instance":"/whoami","request_id":"..."}
```

- `/healthz`、`/readyz` 和没有匹配的路由（404）不经过租户中间件。
- 识别出的租户只是客户端选的，不是访问授权：模块的鉴权中间件要确认当前用户属于这个租户，不一致时返回 403。登录凭证里的租户、按自定义域名查到的租户，也由模块的中间件用 `mtenant.WithID` 放进 ctx，写法见 [mtenant：业务自己确定的租户](../mtenant/README.md#业务自己确定的租户)。

### 健康检查

| 地址 | 检查 | 用途 |
| --- | --- | --- |
| `GET /healthz` | 不检查，只要进程活着就返回 200 | 存活探针（liveness） |
| `GET /readyz` | Ping 数据库和 Redis（配了才检查），全部通过返回 200，否则 503 | 就绪探针（readiness） |

```json
{"status":"ok","checks":{"database":"ok","redis":"ok"}}
```

```json
{"status":"fail","checks":{"database":"ok","redis":"dial tcp 127.0.0.1:6379: connect: connection refused"}}
```

数据库只检查 `database` 段里、启动时打开的连接。运行中按需打开的库（如 `--profile saas` 的业务库）不检查：一个库出故障只影响用它的请求，不会让所有实例一起被摘掉。

失败项的值是错误文本，可能含内部地址，两个地址都不要对公网开放。响应格式和超时见 [mhttpx](../mhttpx/README.md#健康检查)。

## 翻译

`New` 按下面的顺序加载翻译，后加载的覆盖先加载的：

1. mhttpx 自带的翻译（HTTP 状态文本、请求体和鉴权错误）；
2. mvalid 自带的翻译（校验提示语）；
3. app 自带的翻译（`translations/zh-CN.toml`：租户错误的提示语，[自带命令的文字](#命令行的语言)也在这个文件里）；
4. 各模块的 `Translations`，按注册顺序；
5. 项目根目录的 `translations/`，存在时加载。

所以项目想改某条译文（不管是框架的还是模块的），在项目 `translations/<语言>.toml` 里写同一个原文即可：

```toml
# translations/zh-CN.toml
["Not Found"]
other = "页面不存在"
```

翻译文本的写法、语言协商见 [mlang](../mlang/README.md)。

## 命令行

`Main` 执行 `Command` 返回的根命令，出错时把错误打印到标准错误并以状态码 1 退出。根命令的名字是可执行文件名。

退出码只有 0（成功）和 1（出错）：命令不存在、参数不对、配置校验失败、迁移失败、任务返回错误，以及 `module list`、`queue topic list` 这类检查发现了问题，都是 1。部署脚本、定时任务按是否为 0 判断：

```bash
./shop config check > /dev/null || exit 1      # 配置有问题时不上线
./shop migrate up
```

```text
$ go build -o shop ./cmd/shop && ./shop --help
Application built with drugox

Usage:
  shop [flags]
  shop [command]

Available Commands:
  completion  Generate the autocompletion script for the specified shell
  config      Inspect the configuration
  help        Help about any command
  job         List and run the modules' jobs
  lang        Manage interface translations
  migrate     Run and inspect the database migrations
  module      Inspect the registered modules
  queue       Run the consumers and manage the topics and consumer groups of the queue
  route       Inspect the registered routes
  serve       Start the HTTP server
  version     Print the application and drugox versions

Flags:
      --config string     config file (default "config/config.yaml")
      --env-file string   env file, ignored if it does not exist (default ".env")
  -h, --help              help for shop
```

| 命令 | 说明 | 创建组件 |
| --- | --- | --- |
| `serve` | `New` → `Boot` → `Run`，收到 SIGINT、SIGTERM 后优雅关闭 | 是 |
| `lang extract` | 从源码提取待翻译文本，写进各模块和项目的翻译文件 | 否 |
| `config check` | 加载并校验配置，打印生效的配置，敏感值打码 | 否 |
| `module list` | 按注册顺序列出模块，检查模块名和 `Requires` | 否 |
| `route list` | 按路径列出所有路由和注册它们的模块 | 是，不启动 HTTP |
| `job list` | 按模块注册顺序列出所有任务 | 否 |
| `job run <模块名>:<任务名>` | 执行一次任务，给系统定时任务调用 | 是，不启动 HTTP |
| `migrate status` | 列出每个目标库的迁移状态 | 是，不 `Boot` |
| `migrate up` | 执行还没执行的迁移 | 是，不 `Boot` |
| `queue status` | 一个消费组一行，列出积压和待处理的死信 | 是，不 `Boot` |
| `queue topic list` | 列出声明的 topic，对照配置和后端里的实际值 | 是，不 `Boot` |
| `queue topic create` | 建出写了名字的 topic（没声明的照命令行建，可以加进配置文件），或者用 `--all` 建出所有声明了、还不存在的 topic | 是，不 `Boot` |
| `queue consumer list` | 列出配置里的消费组 | 是，不 `Boot` |
| `queue consumer create` | 给消费组定下起始位置，已有的不动；配置里没有的照命令行建，可以加进配置文件 | 是，不 `Boot` |
| `queue consumer lag` | 列出消费组在各分区上的积压 | 是，不 `Boot` |
| `queue consumer run` | 运行消费者，收到 SIGINT、SIGTERM 后平滑停止 | 是，不启动 HTTP |
| `queue dead-letter list` | 列出各消费组待处理的死信条数 | 是，不 `Boot` |
| `queue dead-letter show` | 查看死信 | 是，不 `Boot` |
| `queue dead-letter replay` | 在当前进程里用消费组的处理函数重新处理死信 | 是，不启动 HTTP |
| `queue dead-letter skip` | 不处理，只移动死信的游标 | 是，不 `Boot` |
| `version` | 打印应用、drugox 和 Go 的版本 | 否 |
| 模块的命令 | 见[模块命令](#模块命令) | 是，不启动 HTTP |

### 只挂需要的自带命令

上面的自带命令默认都挂上。只有命令的应用（比如一个 agent 工具）不需要 `serve`、`queue` 这些，用 `Options.BuiltinCommands` 只挂列出的：

```go
app.Main(app.Options{
	Modules:         []app.Module{agent.Module()},
	BuiltinCommands: []string{"version"}, // 只挂 version
})
```

```text
$ ./agent --help
...
Available Commands:
  ask         Ask the agent
  help        Help about any command
  version     Print the application and drugox versions
```

- 按顶层命令名写：`serve`、`lang`、`config`、`module`、`route`、`job`、`migrate`、`queue`、`version`、`completion`。`queue` 要么整个挂上，要么整个不挂，不能只挂其中的子命令。
- 为 `nil`（不写）时全部挂上；空切片 `[]string{}` 一个都不挂，只剩模块的命令和 `help`。
- 没挂的命令既不在帮助里显示，也不能执行，执行时和不存在的命令一样报 `unknown command`、退出码 1，带 `--help` 时也一样（如 `serve --help`），可以用它检查发布的程序里有没有某个命令。它的名字模块也不能用，见下面的构建标签。
- 模块自己的命令不受影响，总是挂上。
- 写了不认识的名字时 `Command`、`Main` panic，列出能写的名字。
- 编译时带上构建标签 `drugox_app_all_commands` 时不管 `BuiltinCommands`，自带命令全部挂上。用了数据库、队列的应用开发和部署时还要执行 `migrate up`、`queue topic create` 等，用带标签编译的程序执行；发布的程序不带标签，只有列出的命令：

```bash
go run -tags drugox_app_all_commands ./cmd/agent migrate up   # 开发、运维用，自带命令都有
go build -o bin/agent ./cmd/agent                          # 发布的程序，只有 version
```

  所以模块的命令不能用任何自带命令的名字（没挂的也不行），两种编译出来的模块命令一样。`drugox new --commands` 生成的项目已经把 Makefile 里开发、运维用的目标写成带标签的，见 [drugox 命令行](../cmd/drugox/README.md)。

### 命令行的语言

自带命令的帮助、提示和命令自己的错误信息有英语和简体中文两种（`en`、`zh-CN`）。语言和 [drugox 命令行](../cmd/drugox/README.md#界面语言)用同一套设置，取第一个设置了的：

1. 环境变量 `DRUGOX_LANG`，如 `DRUGOX_LANG=en ./shop --help`；
2. 用 `drugox lang set zh-CN` 保存的默认语言；
3. 系统语言：`LC_ALL`、`LC_MESSAGES` 或 `LANG`，macOS 和 Windows 上再看系统的语言设置；
4. 英语。

设置的值不是支持的语言时跳过，不报错。和 drugox 不同，应用没有 `--lang` 参数：`lang extract` 和模块的命令可以有自己的 `--lang`。

```text
$ DRUGOX_LANG=zh-CN ./shop queue consumer run
错误：用 group_id 或 --all 说明要运行哪些消费组
$ DRUGOX_LANG=en ./shop queue consumer run
Error: app: say which consumer groups to run with their group ids or --all
```

不翻译的部分，在哪种语言下都一样：

- 表格（`module list`、`route list`、`queue consumer lag` 等）的表头和内容、`queue dead-letter show` 的各项、`config check` 和 `version` 的输出：脚本会解析它们。
- 帮助里的示例命令、`completion` 子命令的帮助，以及参数值不合法时 Go 给出的原因（如 `strconv.ParseInt: ...`；前面的 `invalid argument ...` 会翻译）。
- 不是命令自己产生的错误：加载配置、`New`、`Boot` 和各组件返回的错误是英文原文，只有前面的 `Error:` 会翻译。
- 日志。

脚本、CI 里要让输出固定是英语时设 `DRUGOX_LANG=en`；容器里一般没有设置语言，本来就是英语。

模块命令的帮助也用这个语言，`Commands` 拿到的 `lctx` 带着它；模块命令执行时 `mlang.T(cmd.Context(), ...)` 按配置的 `lang.default_language` 翻译，见[模块命令](#模块命令)。HTTP 响应按请求协商语言。项目的 `translations/` 不会覆盖自带命令的文字。

### 命令的输出和日志

标准输出只有命令自己的输出，可以直接重定向给脚本解析，如 `./shop article list > articles.json`。提示和错误写到标准错误。

`log` 段里控制台输出的 `stream` 只管常驻的 `serve` 和 `queue consumer run`。其他命令（`migrate`、`job run`、`queue status`、模块命令等）的控制台日志总是写到标准错误，配的是 `stdout` 也一样。模块自己写的常驻命令（如[单独的 gRPC 服务](#同时跑别的服务)）也算其他命令，容器平台会收集两个流。`file` 等其他输出不受影响；不经过命令行、自己调用 `New` 时照配置写。

### serve

- 收到 SIGINT、SIGTERM 后，用 `http.shutdown_timeout` 调用 `Shutdown`；关闭期间再收到信号时按默认行为直接退出。
- `Boot` 或 `Run` 失败时也会调用 `Shutdown`，返回的错误包含两边的错误。

### config check

加载配置文件和 `.env`，展开 `${VAR}`，检查段名并校验所有段（模块的段由设了 [`CheckConfig`](#模块配置) 的模块检查），成功时把生效的配置打印成 YAML（`app`、`http` 填好默认值），失败时返回非零：

```text
$ go run ./cmd/shop config check
# config/config.yaml: ok
app:
    env: dev
    name: shop
article:
    page_size: 20
database:
    default:
        default:
            driver: mysql
            dsn: root:******@tcp(127.0.0.1:3306)/shop?parseTime=true
http:
    addr: 127.0.0.1:8080
    idle_timeout: 2m0s
    read_header_timeout: 10s
    read_timeout: 30s
    request_timeout: 0s
    shutdown_timeout: 30s
    write_timeout: 30s
...
```

打码规则：

- key 里含 `password`、`passwd`、`pwd`、`passphrase`、`secret`、`token`、`credential`、`api_key`、`access_key`、`private_key` 的非空值换成 `******`，列表按所在的 key 判断。不区分大小写，`-` 和 `_` 一样，后三个不写下划线（如 `apikey`）也认。`key`、`cache_key` 这类普通的 key 不打码，所以自己加的敏感配置项，名字里要带上面的词；
- 其他 key 的值是 URL 时，把用户信息（`https://user:secret@host`、`https://token@host`）和名字敏感的查询参数（上面这些词，还有 `key`，如 `?access_token=...`、`?key=...`）换成 `******`。令牌写在路径里的 URL（如有的机器人 webhook 地址）认不出来，把 key 取成 `webhook_secret_url` 这样的名字；
- key 里含 `dsn` 的字符串只把里面的密码换成 `******`，支持 URL 形式（`redis://user:secret@host/0`，名字敏感的查询参数也算，如 `?password=secret`）、MySQL 形式（`user:secret@tcp(host:3306)/db`）、键值对形式（`host=db password=secret`、`password="secret"`）和 SQL Server 的分号形式（`server=db;password=secret`）。键值对里认 `password`、`passwd`、`pwd`，不区分大小写；
- 宁可多打码也不漏出密码：URL 里没转义的密码看不出在哪里结束，打码到最后一个 `@`；认不出形式或密码的边界时（如 MySQL 的 DSN 漏写了 `tcp(...)`），整串换成 `******`。

`config check` 不创建组件，不连接数据库和 Redis，适合在发布前检查配置。

### module list

按注册顺序（也就是 `Boot`、`Routes` 的调用顺序）列出传给 `Main` 的模块：

```text
$ go run ./cmd/shop module list
NAME     REQUIRES  PROVIDES                    COMMANDS
user     -         translations, boot, routes  -
article  user      translations, boot, routes  article
```

| 列 | 内容 |
| --- | --- |
| `NAME` | 模块名 |
| `REQUIRES` | `Requires` 里的模块 |
| `PROVIDES` | 模块设置了哪些字段：`translations`、`boot`、`routes`、`jobs`、`consumers`、`shutdown`，按生命周期里用到的顺序排 |
| `COMMANDS` | `Commands` 加到根命令下的命令名 |

空的列显示 `-`。列完后和 `New` 一样检查模块名和 `Requires`，有问题时列表照常打印，再返回错误、退出码非零。没有注册模块时在标准错误打印 `no modules registered`。

`module list` 不读配置，不创建组件，没有配置文件也能执行。列出的是 `main.go` 里注册的模块，生成了但没写进 `main.go` 的模块不会出现。

### route list

和模块命令一样先 `New`、`Boot`（不启动 HTTP），再用 `chi.Walk` 遍历根路由，按路径、方法排序列出所有路由，包括内置的 `/healthz`、`/readyz`：

```text
$ go run ./cmd/shop route list
METHOD  PATH                  MODULE
POST    /admin/articles/      article
DELETE  /admin/articles/{id}  article
GET     /articles             article
GET     /articles/{id}        article
*       /files/*              article
GET     /healthz              -
GET     /readyz               -
GET     /users/{id}           user
```

- `PATH` 是完整路径，已经拼上 `r.Route` 的前缀。`r.Route("/admin/articles", ...)` 里的 `r.Post("/", ...)` 是 `/admin/articles/`，不带末尾斜杠的 `/admin/articles` 也能访问到。
- `Handle`、`HandleFunc` 注册的路由和 `Mount` 挂的普通 handler 匹配所有方法，合并成一行，方法写 `*`；`Mount` 挂的是 chi 路由时，展开列出里面的路由。
- `MODULE` 是注册这条路由的模块，内置路由写 `-`。`route list` 在每个模块的 `Boot`、`Routes` 前后各遍历一次路由，新出现的路由就算这个模块的，所以模块在 `Boot` 里直接往 `a.Router` 上注册的路由也能认出来。
- 只列出最终生效的路由：同一个方法和路径注册了两次时只有一行，模块写的是先注册的那个，看不出被覆盖了。
- `Boot` 会 Ping 配置里的数据库和 Redis，连不上时不列出路由，返回错误。

### job list 和 job run

`job list` 按模块注册顺序列出所有模块的[任务](#模块任务)：完整的任务名 `<模块名>:<任务名>` 和说明，没有说明的写 `-`。它和 `module list` 一样不读配置，没有配置文件也能执行：

```text
$ go run ./cmd/shop job list
NAME                  DESCRIPTION
user:purge            Delete users removed 30 days ago
article:clean_drafts  -
```

`job run <模块名>:<任务名>` 和模块命令一样先 `New`、`Boot`（不启动 HTTP），执行一次任务，结束后 `Shutdown`：

```text
$ go run ./cmd/shop job run article:clean_drafts
time=... level=INFO msg="job started" channel=job job=article:clean_drafts
time=... level=INFO msg="deleted drafts" channel=article count=3 job=article:clean_drafts
time=... level=INFO msg="job finished" channel=job duration=206.125µs job=article:clean_drafts
```

- 开始、结束、失败各一条日志，用 `job` 日志通道，结束和失败的带耗时 `duration`；任务拿到的 ctx 里带着 `job=<模块名>:<任务名>` 和 `a.Lang`，任务里按 ctx 记的日志也带 `job`。
- 任务返回错误或 panic 时记 `job failed`，`job run` 以状态码 1 退出，定时任务那边可以据此报警。panic 会被恢复，日志里带调用栈。
- 收到 SIGINT、SIGTERM 时取消任务的 ctx，任务应当尽快返回；任务返回后照常 `Shutdown`。
- 任务名要写完整，只写 `clean_drafts` 找不到；任务不存在时不启动应用，直接返回错误。`Boot` 失败时不执行任务。
- 要读配置：配置文件至少要有 `app.name`，没有 `app` 段时报 `app: section is required`。

### migrate status 和 migrate up

两个命令执行 `Options.Migrations` 里的[迁移](#数据库迁移)，只创建日志、翻译和选中的数据库连接，不 `Boot`：模块的 `Boot` 可能要用到迁移建的表。都可以用 `--group`、`--conn`、`--database` 缩小范围；给了条件却一个目标库都没选中时（多半是名字写错了）报 `mmigrate: no target database matches …`、退出码 1。一个分组只有一条序号线，不能只执行某个模块的迁移。

`migrate status` 列出每个目标库的迁移状态，只读，不建记录表：

```text
$ go run ./cmd/shop migrate status
TARGET                     DRIVER  VERSION  LATEST  PENDING
business.default           mysql   000002   000003  000003
tenant.cluster_1.tenant_1  mysql   -        000001  000001
```

| 列 | 内容 |
| --- | --- |
| `TARGET` | 目标库 `<分组>.<连接>[.<库>]`，用 `mmigrate.WithDatabases` 配置的共享连接每个库一行 |
| `DRIVER` | 目标库的方言，决定用哪个 `.<驱动>.sql` |
| `VERSION` | 已执行到的序号，还没执行过写 `-` |
| `LATEST` | 迁移文件里最大的序号 |
| `PENDING` | 待执行的序号；数据库比代码新（`VERSION` 比 `LATEST` 大）时写 `ahead of files`；执行过的迁移和现在的文件对不上，或者早先的记录表 `mmigrate_history` 里有没搬过来的记录时写 `mismatch`，原因打到标准错误；连不上、读不了时写 `error`，其他库照样列出，命令最后打印原因、退出码 1 |

`migrate up` 按顺序执行所有待执行的迁移，每执行完一个在 `migrate` 日志通道记一条；某个库没有要执行的迁移时记一条 `msg="mmigrate up to date"`，重复执行时也能看出已是最新：

```text
$ go run ./cmd/shop migrate up
time=... level=INFO msg="mmigrate applied" channel=migrate group=business conn=default database="" version=3 module=article file=000003_20261212_add_articles_slug.article._.sql duration=12.3ms
```

- 出错就停，错误里带目标库、序号、文件名和第几条语句，退出码非零；修好后重新执行，会从失败的那个迁移接着执行。
- 选中的库里有连不上的时，一个迁移都不执行，提示用 `--conn`、`--group` 选其他库先执行；没选中的库不连接，坏了也不影响。
- 执行过的迁移换成了别的、或者改了语句时报 `mmigrate: applied migration does not match its file`，这个库一个迁移都不执行，处理办法见 [mmigrate：只能往前](../mmigrate/README.md#只能往前)。
- **不加锁**：几个进程同时执行同一个库会互相冲突。在部署流程里单独执行一次，不要写进每个副本的启动命令。
- 收到 SIGINT、SIGTERM 时，把正在执行的迁移执行完、记好记录再停，不开始下一个；等的时候在 `migrate` 日志通道记一条 `mmigrate stopping: waiting for the running migration`。再收到一次信号时直接退出，和被 SIGKILL 强杀一样，MySQL、Oracle 上要先核对正在执行的迁移生效了没有，再重新执行，见 [mmigrate：执行过程](../mmigrate/README.md#执行过程)。
- 新增独立连接后，可以只迁移该连接，执行 `migrate up --group tenant --conn tenant_6`。共享连接用 `Options.MigrationOptions` 传入 `mmigrate.WithDatabases`，再用 `--database` 选择库名。
- 业务库登记在表里的项目，可以在 `Options.PrepareMigrations` 中按 `mmigrate.Filter` 查登记表，返回这些库的连接配置（`mdb.Config`），由命令打开。调用时 `a` 里只有 `Config`、`Log`、`Lang` 和 `DB`，`a.DB` 里只有默认连接 `default.default`，还没执行模块的 `Boot`。预览和状态查询也走这里，回调只读，首次迁移时需处理登记表还不存在的情况。
- `Options.Migrations` 为 `nil` 时在标准错误打印 `no migrations registered`，不读配置；没配 `database` 段时返回错误。
- `--dry-run` 什么都不执行，也不建记录表：和 `migrate status` 一样只读数据库，在标准输出按执行顺序列出每个目标库上要执行的文件。没有要执行的迁移时和真的执行一样什么都不打印；数据库比代码新的目标库真的执行时会跳过，在标准错误提示 `would skip <目标库>: the database is ahead of the files (...)`。检查和出错跟真的执行一样：

  ```text
  $ go run ./cmd/shop migrate up --dry-run
  would apply 1 migration on business.default:
    000003_20261212_add_articles_slug.article._.sql
  would apply 1 migration on tenant.cluster_1.tenant_1:
    000001_20261210_create_tenants.tenant._.sql
  ```

### queue 命令

`queue` 的子命令操作配置里 `queue` 段的[队列](../mqueue/README.md)，没配 `queue` 段时返回错误，提示用 `drugox queue add` 给项目加上队列。`queue consumer run` 和 `queue dead-letter replay` 要调用处理函数，和 `job run` 一样先 `New`、`Boot`（不启动 HTTP），结束后 `Shutdown`；其余子命令只 `New`、不 `Boot`。部署时按 `migrate up` → `queue topic create --all` → `queue consumer create --all` → `serve`、`queue consumer run` 的顺序执行。

- 会改动后端或运行消费者的命令（`topic create`、`consumer create`、`consumer run`）必须写名字或 `--all`，不能都写，漏写名字不会变成全部；只读的命令不写名字时列出全部。
- 名字按配置找：只有一个连接上有就是它；几个连接上都有时用 `--connection` 指明，否则报错。`--connection` 不写名字时只看这个连接。
- `--connection` 只能写配置里已有的连接，写了别的名字时报错，列出已有的连接。`topic create`、`consumer create` 按名字建时，错误里还给出 Kafka 和数据库两种连接的配置：拷贝一种到配置文件的 `queue` 段末尾，改成实际的值，再执行一遍。命令自己不加连接；两个连接用同一个库时，topic 和消息是共用的。
- 表格空的格子写 `-`，可以按空白分列。

`queue topic list [topic...]` 列出声明的 topic，对照配置的要求和后端里的实际值：

```text
$ go run ./cmd/shop queue topic list
NAME                 CONNECTION  PARTITIONS  RETENTION  ACTUAL_PARTITIONS  ACTUAL_RETENTION  STATUS
order.created        main        6          168h       6                  168h              ok
order.inventory.dlq  main        3          720h       -                  -                 missing
audit.log            events      1          forever    3                  forever           partitions_mismatch
```

| 列 | 内容 |
| --- | --- |
| `PARTITIONS`、`RETENTION` | 配置里的分区数和保留时间，保留时间为 0 写 `forever` |
| `ACTUAL_PARTITIONS`、`ACTUAL_RETENTION` | 后端里的实际值；不存在时写 `-`，读不到保留时间（如 Kafka 上没有 DescribeConfigs 权限）写 `unknown`；数据库后端按配置删除过期的消息，实际保留时间写 `-` |
| `STATUS` | `ok`、`missing`、`partitions_mismatch`、`retention_mismatch`，几项不一致时用逗号连起来 |

只有 `missing` 时退出码非零：不一致只是标出来，不影响收发。

`queue topic create (--all | topic...)` 在后端里建出还不存在的 topic，按配置的分区数和保留时间，已有的不动，所以 `--all` 可以每次部署都执行：

```text
$ go run ./cmd/shop queue topic create --all
created topic order.inventory.dlq on connection main
```

- 没有“允不允许建”的开关，能不能建由后端的权限决定。后端拒绝时接着建别的，最后命令失败。
- 配置里还没有声明的 topic 用 `--partitions`、`--retention` 给出分区数和保留时间，建在 `--connection` 指明的连接上（只有一个连接时可以不写）。加 `--save-config` 时再把它加进 `--config` 指定的配置文件里这个连接的 `topics` 末尾，照最后一项的写法和缩进写，文件里的注释、空行和别的内容都不动；连接还没有 `topics` 时（如 `drugox queue add` 刚加上的连接）在连接的最后加上它：

  ```text
  $ go run ./cmd/shop queue topic create order.refunded --connection main --partitions 6 --retention 168h --save-config
  created topic order.refunded on connection main
  added topic order.refunded to connection main in config/config.yaml
  ```

  不加 `--save-config` 时只在后端里建，配置文件不变，在标准错误提示这个 topic 还没有声明：应用只能收发配置里声明的 topic。之后加上 `--save-config` 再执行一遍就会写进配置。

  已经声明过的 topic 不用写这两个参数，写了就要和配置一样。`topics` 写成 `[...]`、是空列表这类没法自动加的写法时命令失败，错误里给出要手动加的那一项。
- `--dry-run` 什么都不改：在标准输出打印数据库连接上要执行的 SQL，可以直接存成文件交给 DBA 执行；Kafka 连接跳过，在标准错误打印 `skipped connection <连接>: driver kafka has no SQL to print`；有 `--save-config` 时要加进配置文件的那几行也打到标准错误。
- 数据库连接要先用迁移建好表，见 [mqueue/database](../mqueue/database/doc.go)。

`queue consumer list [group_id...]` 列出配置里的消费组，不读后端。它和 `queue topic list` 一起就是运维要建的全部东西：

```text
$ go run ./cmd/shop queue consumer list
GROUP_ID          CONNECTION  TOPICS         ON_EXHAUSTED  DEAD_LETTER_TOPIC    DEAD_LETTER_GROUP_ID
order.inventory   main        order.created  dead_letter   order.inventory.dlq  order.inventory.dead-letter
order.statistics  main        order.created  drop          -                    -
```

`TOPICS` 是订阅的 topic，多个用逗号分隔。

`queue consumer create (--all | group_id...)` 给消费组在它订阅的每个分区上定下起始位置：`auto_offset_reset` 是 `earliest` 时是还保留着的最早一条，`latest` 时是这一刻的末尾。死信消费组一起建，从最早一条死信开始，结果单独一行。已经有位置的分区不动，正在运行的 Kafka 消费组也不动（它的分区已经由运行中的成员定了），所以可以每次部署都执行：

```text
$ go run ./cmd/shop queue consumer create --all
created consumer group order.inventory on connection main: start offsets set on 6 partitions
created consumer group order.inventory.dead-letter on connection main: start offsets set on 3 partitions
consumer group order.statistics on connection main: no start offsets to set, its partitions have them or it is running
```

配置里没有的消费组用 `--topic`（订阅的 topic，可以重复写，也可以用逗号分隔）和 `--auto-offset-reset`（`earliest` 或 `latest`）给出参数，建在 `--connection` 指明的连接上（只有一个连接时可以不写）。订阅的 topic 要在后端里存在，不必在配置里声明：

```text
$ go run ./cmd/shop queue consumer create order.refund --connection main --topic order.refunded --auto-offset-reset earliest
created consumer group order.refund on connection main: start offsets set on 6 partitions
```

- 这样建的消费组没有死信消费组。要单独给一个死信消费组定下起始位置，就把它当作订阅死信 topic、从 `earliest` 开始的消费组来建。
- 不加 `--save-config` 时配置文件不变，应用运行不了这样建的消费组，命令在标准错误提示这一点；已配置的消费组的死信消费组不提示。
- 加 `--save-config` 时再把它加进配置文件里这个连接的 `consumers` 末尾，写法和 `topic create` 一样。命令行没有的项写成常用的值：

  ```text
  $ go run ./cmd/shop queue consumer create order.refund --connection main --topic order.refunded --auto-offset-reset earliest --save-config
  created consumer group order.refund on connection main: start offsets set on 6 partitions
  added consumer group order.refund to connection main in config/config.yaml
  the application does not start until a module registers a handler for consumer group order.refund, add this to its Consumers: {Connection: "main", GroupID: "order.refund", Handler: ...}
  or generate the handler and register it with drugox module consumer add <module> --connection main --topic order.refunded --group order.refund
  messages are dropped when the attempts are used up; to keep them, change on_exhausted to dead_letter and add a dead letter topic and group
  ```

  - 配置里的消费组要有代码里注册的处理函数，注册之前 `serve`、`queue consumer run` 等要 `Boot` 的命令都启动失败，`migrate` 和 `queue` 里不 `Boot` 的命令照常能用。处理函数可以用 `drugox module consumer add` 加到已有的模块里，见[drugox 命令行：给已有的模块加消费处理](../cmd/drugox/README.md#给已有的模块加消费处理)；它也能把配置（连同死信）一起加上，不必先执行这条命令。
  - 次数用完后怎么办写的是 `on_exhausted: drop`：这样建的消费组没有死信消费组。
  - 订阅的 topic 要先在配置里声明，没有时命令失败、什么都不建，先执行 `queue topic create <topic> ... --save-config`。读别的消费组的死信的消费组不能加进配置。
- 配置里有的消费组不用写这两个参数，写了就要和配置一样。

`--dry-run` 和 `topic create` 一样。部署时先建消费组再启动，用 `latest` 的消费组才不会漏掉启动前那段时间的消息。

`queue consumer lag [group_id...]` 列出消费组在订阅的 topic 各分区上的积压。`COMMITTED` 是已提交的位置（下一条要读的），还没提交过写 `-`；`LAG` 是之后还没处理的条数：

```text
$ go run ./cmd/shop queue consumer lag order.inventory
GROUP_ID         CONNECTION  TOPIC          PARTITION  COMMITTED  LAG
order.inventory  main        order.created  0          1523       0
order.inventory  main        order.created  1          -          12
```

`queue status [group_id...]` 把上面的积压和下面 `queue dead-letter list` 的数按消费组加在一起，一个消费组一行，用来先看一眼哪里有事，再用那两个命令看各分区。`LAG` 是各分区积压之和；`DEAD_LETTERS` 是待处理的死信条数，`OLDEST_DEAD_LETTER` 是其中最早一条写进死信 topic 的时间，没有时写 `-`；没有死信 topic 的消费组这两项都写 `-`：

```text
$ go run ./cmd/shop queue status
GROUP_ID          CONNECTION  LAG  DEAD_LETTERS  OLDEST_DEAD_LETTER
order.inventory   main        12   3             2026-05-12T10:30:00.123+08:00
order.statistics  main        0    -             -
```

有一个消费组的数取不到时（比如 topic 还没建），它没有这一行，命令非零退出，其余的照常列出。

`queue consumer run (--all | group_id...)` 运行写了名字的消费组的消费者，`--all` 运行全部，一直运行到收到 SIGINT、SIGTERM，日志写进 `queue` 通道：

```text
$ go run ./cmd/shop queue consumer run --all
time=... level=INFO msg="consumer started" channel=queue connection=main group_id=order.inventory topics=[order.created]
```

- 它是常驻进程，和 `serve` 分开部署，比如单独的容器或 systemd 服务；同一个消费组跑多个实例时分摊分区。
- 运行前先检查订阅的 topic 和死信 topic 都存在，缺一个就什么都不运行。
- 收到信号后不再读新消息，等正在处理的消息处理完、提交后再 `Shutdown`；这期间再收到信号时直接退出。
- 没配消费组时返回错误；`group_id` 不存在时返回包装 `mqueue.ErrGroupNotFound` 的错误。

`queue dead-letter` 的子命令查看、处理死信。每个 `on_exhausted: dead_letter` 的消费组有专用的死信 topic 和死信消费组，死信消费组提交的位置是游标：之前的处理过（重新处理或跳过），之后的待处理。处理过的死信不删除，按死信 topic 的保留时间过期，见 [mqueue](../mqueue/README.md#死信)。

`queue dead-letter list [group_id...]` 列出消费组（默认所有进死信的）在死信 topic 各分区上待处理的条数和最早一条的时间：

```text
$ go run ./cmd/shop queue dead-letter list
GROUP_ID         CONNECTION  TOPIC                PARTITION  PENDING  OLDEST_PENDING
order.inventory  main        order.inventory.dlq  0          3        2026-12-15T10:18:14.628+08:00
order.inventory  main        order.inventory.dlq  1          0        -
```

`queue dead-letter show <group_id>` 按分区、位置的顺序查看待处理的死信，默认最多 10 条（`--limit`，0 表示全部），`--partition` 只看这些分区；`--partition` 只写一个时可以用 `--offset` 查看这个位置的一条，处理过的也能看。不是 UTF-8 的内容写成 `base64:...`：

```text
$ go run ./cmd/shop queue dead-letter show order.inventory --limit 1
order.inventory.dlq partition 0 offset 0
  time:             2026-12-15T10:18:14.628+08:00
  mqueue.topic:     order.created
  mqueue.partition: 1
  mqueue.offset:    1523
  mqueue.time:      2026-12-15T10:18:14.623+08:00
  mqueue.group_id:  order.inventory
  mqueue.attempts:  5
  mqueue.error:     stock: warehouse unavailable
  x-tenant-id:      shop_1
  key:              A1001
  header:           trace-id: 4bf92f3577b34da6
  value:            {"id":"A1001"}
showing 1 of 3 pending dead letters, use --limit to see more
```

`queue dead-letter replay <group_id>` 在命令自己的进程里按顺序把待处理的死信交给这个消费组的处理函数，成功一条游标移过一条，遇到失败就停，返回错误；不往任何 topic 写，订阅同一个 topic 的别的消费组不会再收到。`queue dead-letter skip <group_id>` 不处理，只把游标移过去。两个命令都要写 `--all` 或 `--limit n`（按分区、位置的顺序取前 n 条），`--partition` 只处理这些分区，输出每个分区处理的条数和下一条待处理的位置：

```text
$ go run ./cmd/shop queue dead-letter replay order.inventory --limit 2
replayed 2 dead letters of order.inventory
PARTITION  COUNT  NEXT_OFFSET
0          2      2
```

- `replay` 要 `Boot` 应用，处理函数和 `queue consumer run` 里的一样；`skip` 只 `New`。消费者运行时也可以执行。
- 收到 SIGINT、SIGTERM 时停下：已经移过游标的算处理完，正在处理的那条处理完才停，剩下的仍然待处理。
- 消费组是 `drop` 的返回包装 `mqueue.ErrNoDeadLetter` 的错误，`--offset` 的死信不存在时返回包装 `mqueue.ErrDeadLetterNotFound` 的错误，`replay` 停在一条失败的死信上时返回 `*mqueue.DeadLetterError`。
- `--dry-run` 什么都不改：按同样的 `--all`、`--limit`、`--partition` 选出死信，在标准输出打印总结和每条死信在死信 topic 上的分区、位置和写进去的时间（再用 `show --partition --offset` 查看某一条），不调用处理函数，也不移动游标。检查和出错跟真的执行一样，`replay --dry-run` 也照样 `Boot` 应用：

  ```text
  $ go run ./cmd/shop queue dead-letter skip order.inventory --limit 2 --dry-run
  would skip 2 dead letters of order.inventory
  TOPIC                PARTITION  OFFSET  TIME
  order.inventory.dlq  0          0       2026-12-15T10:18:14.628+08:00
  order.inventory.dlq  0          1       2026-12-15T10:18:15.102+08:00
  ```

### lang extract

```bash
go run ./cmd/shop lang extract --src . --module-root internal/module --lang zh-CN,ja --prune
```

| flag | 默认值 | 说明 |
| --- | --- | --- |
| `--src` | `.` | 要扫描的目录 |
| `--module-root` | `internal/module` | 模块所在的目录 |
| `--lang` | 配置里 `lang.languages` 除源语言外的所有语言 | 要生成翻译文件的语言 |
| `--prune` | `false` | 删除代码里已经不用的条目；覆盖 drugox 自带译文的条目（原文在 mhttpx、mvalid、app 自带的翻译里，如 `["Not Found"]`）不算不用，照样保留 |
| `--dry-run` | `false` | 不写文件，只打印每个文件和其中的条目会怎样变 |

扫描源码里的 `mlang.T`、`TC`、`FormatPlural`，`<module-root>/<模块>/` 下的文本写进 `<module-root>/<模块>/translations/<语言>.toml`，模块外的写进项目的 `translations/<语言>.toml`。已有的翻译保留，新文本写成空占位，文件里的注释不保留：

```text
$ go run ./cmd/shop lang extract
internal/module/article/translations/zh-CN.toml: 1 added, 1 kept, 0 obsolete, 0 pruned
```

加 `--dry-run` 时什么文件都不写：每个文件打印一行，说明它会新建（`would create`）、更新（`would update`）还是不变（`would leave ... unchanged`），条数和真的执行时一样；下面每行一个新增的（`added`）和代码里不再使用的（`obsolete`，加 `--prune` 时是 `pruned`）条目，原文写成带引号的字符串，换行等字符转义。只是格式不同、多了注释的文件真的执行时也会整个重写，所以也算更新：

```text
$ go run ./cmd/shop lang extract --dry-run --prune
would update internal/module/article/translations/zh-CN.toml: 1 added, 1 kept, 1 obsolete, 1 pruned
  added: "Article not found"
  pruned: "Old title"
```

没传 `--lang` 时才读取配置；配置里只有源语言时提示 `no target languages` 并直接返回。扫描规则和警告见 [mlang](../mlang/README.md#提取翻译文本)。

### version

```text
$ go run ./cmd/shop version
app:    example.com/shop (devel)
drugox: (devel)
go:     go1.27.0
```

版本取自编译信息（`debug.ReadBuildInfo`）：`app` 是主模块的路径和版本，`drugox` 是依赖里 drugox 的版本（有 `replace` 时取替换后的）。`go run` 或用 `replace` 指向本地目录时显示 `(devel)`。

发布的程序要显示能追溯的版本：

- `app`：在 git 仓库里用 `go build`（`make build`）编译，Go 会把版本写进程序。提交打了 tag 时是 tag，如 `v1.2.0`；没打 tag 时是带提交时间和哈希的伪版本，如 `v0.0.0-20261216235847-c6b135f556fa`；有没提交的改动时后面加 `+dirty`。不在 git 仓库里、`go run`、用 `-buildvcs=false` 编译时是 `(devel)`。所以发布前先提交、打 tag，再编译：`git tag v1.2.0 && make build`。
- `app`（镜像）：镜像的构建上下文里没有 `.git`，生成的 `Dockerfile` 用构建参数 `VERSION` 写入版本。`make docker-build` 传的是 `git describe --tags --always --dirty` 的结果，如 `v1.2.0`、`v1.2.0-3-gc6b135f`（tag 之后 3 个提交）、没有 tag 时的 `c6b135f`，有没提交的改动时后面加 `-dirty`；直接用 `docker build` 时加 `--build-arg VERSION=<版本>`，不加就是 `(devel)`。自己写的编译命令也可以这样写入，它优先于 Go 写进程序的版本：`go build -ldflags "-X github.com/qq1060656096/drugox/app.buildVersion=v1.2.0" ./cmd/app`。
- `drugox`：是项目 `go.mod` 里 drugox 的版本，`go list -m github.com/qq1060656096/drugox` 可以查看。`drugox new --replace` 生成的项目用 `replace` 指向本地的 drugox，显示 `(devel)`；发布前去掉 `replace`，依赖正式发布的版本，见[升级 drugox](../docs/guides/upgrade.md)。

## 驱动

app 空导入了框架自带的这些驱动，配置里可以直接写对应的 `driver`：

| 包 | 配置 |
| --- | --- |
| `mdb/mysql` | `database.<组>.<名>.driver: mysql` |
| `mcache/memory` | `cache.bins.<名>.driver: memory` |
| `mcache/redis` | `cache.bins.<名>.driver: redis` |
| `mcache/null` | `cache.bins.<名>.driver: "null"`（要加引号） |
| `mqueue/database` | `queue[<连接>].connection.driver: database` |
| `mqueue/kafka` | `queue[<连接>].connection.driver: kafka` |

其他数据库驱动需要 cgo 或额外的依赖，用到时在 `main.go` 里自己空导入：

```go
import (
	_ "github.com/qq1060656096/drugox/mdb/postgres"
	// _ "github.com/qq1060656096/drugox/mdb/sqlserver"
	// _ "github.com/qq1060656096/drugox/mdb/oracle"
	// _ "github.com/qq1060656096/drugox/mdb/sqlite"
)
```

各驱动的说明见 [mdb](../mdb/README.md#驱动)。

## 不做的事

| 不做 | 原因和替代办法 |
| --- | --- |
| 模块自动发现（扫描 `modules/` 目录） | 模块显式写在 `Options.Modules` 里，用到哪些模块在 `main.go` 里一眼看清 |
| 钩子和事件订阅 | 只按注册顺序调用 `Boot`、`Routes`、`Shutdown`；模块之间协作时直接调用对方导出的函数。只在 `serve` 时启动的服务见[同时跑别的服务](#同时跑别的服务) |
| 启用模块时自动启用它依赖的模块 | `Requires` 只检查，缺了就报错，要用的模块自己写进 `main.go` |
| 运行时启用、卸载模块 | 模块在编译时确定，改模块列表要改 `main.go` 重新编译 |
| 任务调度（一次执行所有模块的任务、请求结束后顺带执行、全局锁） | 每个任务单独执行，执行时间写在 crontab 或 K8s CronJob 里；要加锁的任务自己加 |
| 在定时任务里顺带处理队列 | 消费者在 `queue consumer run` 常驻进程里运行，有消息就处理 |
| 回退已执行的迁移、卸载模块 | 迁移只能往前，要撤销改动就新增一个迁移；模块在编译时确定，没有卸载 |
| 指标 | 用 [client_golang](https://github.com/prometheus/client_golang)：在模块的 `Routes` 里 `r.Handle("/metrics", promhttp.Handler())`，请求耗时用 `promhttp.InstrumentHandlerDuration` 包成[全局中间件](#全局中间件和跨域)。不要对公网开放；要单独的端口，或者 `tenant` 段配了 `required: true` 时，见[同时跑别的服务](#同时跑别的服务) |
| 链路追踪 | 用 OpenTelemetry：`otelhttp.NewMiddleware("shop")` 放进 `Options.Middlewares`，在模块的 `Boot` 里创建 `TracerProvider` 并 `otel.SetTracerProvider`，在 `Shutdown` 里关闭它。日志要带 `trace_id` 时，在它后面再加一个中间件，用 `mlog.WithAttrs` 放进 ctx |
| pprof | 在模块的 `Routes` 里 `r.Mount("/debug", middleware.Profiler())`（`chi/v5/middleware`），地址是 `/debug/pprof/`。不要对公网开放 |
| 生成 OpenAPI 文档 | 手写 `openapi.yaml`，用 embed 嵌入，在模块的 `Routes` 里加一条路由返回它；或者用 [swag](https://github.com/swaggo/swag) 从 `entry` 处理函数的注释生成。校验规则写在 `biz` 的 Params 上，工具读的是 `service` 的 Input，必填、长度等要自己补 |
| gRPC | 写成模块自己的命令，单独起一个进程，见[同时跑别的服务](#同时跑别的服务) |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrInvalidModule` | 模块名不合法、重复，或和核心配置段重名 |
| `ErrUnmetRequirement` | 模块 `Requires` 里的模块没注册、注册在它后面，或模块依赖了自己 |
| `ErrUnknownSection` | 配置里有既不是核心段、也不是模块名的顶层段 |
| `mconfig.ErrNotFound` | 配置文件不存在 |

都用 `errors.Is` 判断。`New` 返回的配置错误用 `errors.Join` 汇总，可能同时包含多个：

```go
_, err := app.New(ctx, opts)
if errors.Is(err, app.ErrUnknownSection) {
	// 配置里有拼错的段名
}
```

`Boot`、`Shutdown` 里模块返回的错误被包装成 `app: boot module <名字>: ...`、`app: shutdown module <名字>: ...`，可以用 `errors.Is`、`errors.As` 取到原始错误。

模块命令和内置命令重名时 `Command`、`Main` panic。本包返回的错误文本都以 `app:` 开头，如 `app: ping database: ...`、`app: listen :8080: ...`；各组件返回的错误保留它们自己的前缀。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Main(opts)` | 执行根命令，出错时打印错误并以状态码 1 退出 |
| `Command(opts) *cobra.Command` | 根命令：`serve`、`lang extract`、`config check`、`module list`、`route list`、`job list`、`job run`、`migrate status`、`migrate up`、`queue status`、`queue topic list`、`queue topic create`、`queue consumer list`、`queue consumer create`、`queue consumer lag`、`queue consumer run`、`queue dead-letter list`、`show`、`replay`、`skip`、`version` 和模块的命令 |
| `New(ctx, opts) (*App, error)` | 读取配置、按需创建组件并装配路由，返回还没有 `Boot` 的 `App` |
| `Options` | `Main`、`Command`、`New` 的参数：`ConfigFile`、`EnvFile`（`Command` 里是 `--config`、`--env-file` 的默认值）、`Modules`、`Middlewares`、`PrepareConnections`、`Migrations`、`PrepareMigrations`、`MigrationOptions`、`BuiltinCommands`、`LookupEnv` |
| `App` | 应用内核：`Name`、`Env`、`Config`、`Log`、`Lang`、`DB`、`Redis`、`Cache`、`Queue`、`Router`、`Modules` |
| `(*App).Boot(ctx) error` | Ping 依赖服务，按注册顺序调用模块的 `Boot` 和 `Routes` |
| `(*App).Run(ctx) error` | 启动 HTTP 服务并阻塞到 ctx 取消 |
| `(*App).Shutdown(ctx) error` | 关闭 HTTP 服务、模块和组件 |
| `(*App).Handler() http.Handler` | 装配好的根路由，测试里交给 `httptest` |
| `Module` | 模块声明：`Name`、`Requires`、`Translations`、`Boot`、`Routes`、`Shutdown`、`Commands`、`Jobs`、`Consumers` |
| `Consumer` | 模块的一个消费者：`Connection`、`GroupID`、`Handler`，见[模块消费者](#模块消费者) |
| `HTTPConfig` | `http` 段 |
| `EnvDev`、`EnvTest`、`EnvProd` | `app.env` 的取值 |
| `ErrInvalidModule` | 模块名不合法 |
| `ErrUnmetRequirement` | 模块的依赖没满足 |
| `ErrUnknownSection` | 未知的顶层配置段 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/app
```

## 测试

```bash
go test ./app/...
```

`example_test.go` 里有一个完整的示例模块（翻译、`Boot`、`Routes`、`Shutdown`、`Commands`、`Jobs`），`ExampleMain`、`ExampleNew`、`ExampleCommand` 需要配置文件，只编译、不运行。

集成测试检查 `/readyz` 和 Redis 缓存，需要 MySQL 和 Redis：

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/?parseTime=true' \
DRUGOX_TEST_REDIS_ADDR=127.0.0.1:6379 \
go test -tags integration ./app/...
```

没有设置环境变量时，相关测试会被跳过。

模块用 `New` → `Boot` → `Handler` → `Shutdown` 测试，不用启动 HTTP 服务：

```go
func TestArticle(t *testing.T) {
	a, err := app.New(t.Context(), app.Options{
		ConfigFile: "testdata/config.yaml",
		EnvFile:    "testdata/.env",
		Modules:    []app.Module{article.Module()},
		LookupEnv:  func(string) (string, bool) { return "", false }, // 不读系统环境变量
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, a.Shutdown(context.Background())) })
	require.NoError(t, a.Boot(t.Context()))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/articles/2", nil)
	req.Header.Set("Accept-Language", "zh-CN")
	a.Handler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), "文章不存在")
}
```

- 数据库驱动由 `main` 包空导入（drugox 生成的项目在 `cmd/app/driver.go`），测试编译不到 `main` 包。配置里用了 app 没有自带的驱动（如 SQLite）时，测试文件也要空导入，如 `_ "github.com/qq1060656096/drugox/mdb/sqlite"`，否则 `New` 报 `unknown driver "sqlite"`，见[驱动](#驱动)。
- drugox 生成的项目里业务库是默认库（`database.default.default`）：应用在入口自动绑定，仓储用 `mdb.Default.DB(ctx)` 取会话，测试可用 `mdb.Default.WithDB(ctx, a.DB.MustDefault().DB())` 绑定。多租户的项目另有别的库，经项目的 `internal/infra/idb` 取：`drugox new --profile tenant-db` 的每个租户一个库，在 `tenant` 分组；`--profile saas` 的几家租户合用一个业务库，在 `business` 分组，默认库是它的公共库。
- 项目的 `translations/` 按当前目录查找；测试在包目录下运行，需要时用 `t.Chdir` 切到项目根目录。
- `New` 不改 `slog` 的默认 logger，并行的测试各自用自己的 `a.Log`。
