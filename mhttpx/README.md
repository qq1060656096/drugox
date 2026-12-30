# mhttpx

`mhttpx` 包给 HTTP 处理器提供统一的写法：处理器直接 `return err`，错误按 [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457)（problem details）写成 JSON；JSON 请求体严格解析，解码后可以直接用 [mvalid](../mvalid/README.md) 校验。另外有请求 ID、访问日志、panic 恢复、超时这几个常用中间件，健康检查和静态文件两个处理器，以及鉴权中间件的接口和一个 Bearer Token 示例。

```go
import "github.com/qq1060656096/drugox/mhttpx"
```

业务代码最常用的是这几个：

| 名称 | 用途 |
| --- | --- |
| `Handle(h)` | 包装返回 `error` 的处理器，出错时写 Problem 响应 |
| `NotFound(detail)`、`Conflict(detail)` 等 | 带状态码的错误 |
| `Decode[T](r)`、`Bind(r, &v)` | 解码 JSON 请求体，再用 mvalid 校验 |
| `ReadJSON(r, &v)` | 只解码 JSON 请求体，校验交给业务层 |
| `WriteJSON(w, status, v)` | 写 JSON 响应 |
| `Static(prefix, fsys)` | 挂一个静态文件目录，见[静态文件](#静态文件) |

中间件和处理器都是标准库形态（`func(http.Handler) http.Handler`、`http.Handler`），`http.ServeMux`、chi 等路由都能直接用，本包不依赖 chi。

用 `app` 包启动的项目不用自己装配：`app` 已经装好 `ErrorLog`、最先加载 mhttpx 的翻译，按[推荐的顺序](#中间件)装好中间件，把 404、405 也写成 Problem，并注册了 `/healthz`、`/readyz`。模块里直接用 `Handle`、`Decode`、`*Error` 这些就行。下面的[快速开始](#快速开始)是不用 `app`、单独使用 mhttpx 的写法。

本包不做用户模块、登录、JWT 解析，也不做权限和角色授权、响应缓存。

## 特点

- **处理器直接返回错误**：`Handle` 包装 `func(w, r) error`，错误交给 `WriteError` 统一写响应，不用每个处理器自己拼错误 JSON。
- **统一的错误格式**：所有错误响应都是 `application/problem+json`，标准字段之外加了业务错误码 `code`、字段错误 `errors` 和 `request_id`。
- **内部错误不外泄**：不认识的错误一律 500，响应里不带错误信息；`*Error` 的内部原因 `Err` 只写日志。5xx 自动记日志。
- **严格的请求体解析**：未知字段、多个 JSON 值、字符串里有空字符、超过 1 MiB 都返回 400，说明告诉客户端具体哪里不对。
- **校验失败统一 422**：`Bind`、`Decode` 用 [mvalid](../mvalid/README.md) 校验，`WriteError` 把 `*mvalid.Error` 写成 422 和字段错误列表；校验写在业务层（如模块的 `biz`）时也一样。
- **请求 ID 串起响应和日志**：`RequestID` 把同一个 ID 写进响应头、Problem 的 `request_id` 和这次请求的所有日志。
- **鉴权只定接口**：`Authenticator` 识别身份，`Authenticate`、`RequireAuth` 负责放行和拒绝，令牌怎么签发、怎么校验由业务决定。

## 快速开始

`config.yaml`：

```yaml
log:
  level: info
  outputs:
    - driver: console
lang:
  default_language: en
  languages: [en, zh-CN]
```

`main.go`：

```go
type CreateArticleInput struct {
	Title string   `json:"title" validate:"required,max=200"`
	Tags  []string `json:"tags" validate:"max=5,dive,min=1"`
}

func createArticle(w http.ResponseWriter, r *http.Request) error {
	in, err := mhttpx.Decode[CreateArticleInput](r) // 绑定 + 校验
	if err != nil {
		return err // 请求体有问题返回 400，校验失败返回 422
	}
	return mhttpx.WriteJSON(w, http.StatusCreated, in)
}

func run() error {
	src, err := mconfig.Load("config.yaml")
	if err != nil {
		return err
	}

	var logCfg mlog.Config
	if err := src.Decode("log", &logCfg); err != nil {
		return err
	}
	logger, err := mlog.New(logCfg)
	if err != nil {
		return err
	}
	defer logger.Close()

	var langCfg mlang.Config
	if err := src.Decode("lang", &langCfg); err != nil {
		return err
	}
	tr, err := mlang.New(langCfg)
	if err != nil {
		return err
	}
	// 最先加载 drugox 自带的翻译：mhttpx 的状态标题和请求体错误，mvalid 的校验提示语
	for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS()} {
		if err := tr.Load(fsys); err != nil {
			return err
		}
	}

	mux := http.NewServeMux()
	mux.Handle("POST /articles", mhttpx.Handle(createArticle))
	mux.Handle("GET /healthz", mhttpx.Health(nil))
	mux.Handle("GET /readyz", mhttpx.Health(nil)) // 要检查数据库等依赖时，见下面的“健康检查”

	// 从里往外包，请求经过的顺序是 RequestID → 语言协商 → AccessLog → Recoverer → ErrorLog → Timeout → mux
	var h http.Handler = mux
	h = mhttpx.Timeout(30 * time.Second)(h)
	h = mhttpx.ErrorLog(logger.Channel("http"))(h) // WriteError 用它记录 5xx
	h = mhttpx.Recoverer(logger.Channel("http"))(h)
	h = mhttpx.AccessLog(logger.Channel("access"))(h)
	h = tr.Middleware(h)
	h = mhttpx.RequestID(h)
	return http.ListenAndServe(":8080", h)
}
```

```text
$ curl -X POST localhost:8080/articles -d '{"tags":[""]}'
{"type":"about:blank","title":"Unprocessable Entity","status":422,"instance":"/articles","errors":[{"field":"title","rule":"required","message":"title is required"},{"field":"tags[0]","rule":"min","message":"tags[0] length must be at least 1"}],"request_id":"DHVPE2MGTLIY4FSG7YGQWDO3JA"}

$ curl -X POST localhost:8080/articles -H 'Accept-Language: zh-CN' -d '{"tags":[""]}'
{"type":"about:blank","title":"请求数据校验失败","status":422,"instance":"/articles","errors":[{"field":"title","rule":"required","message":"title 不能为空"},{"field":"tags[0]","rule":"min","message":"tags[0] 长度不能少于 1 个字符"}],"request_id":"6ELBFG5SFTEH7T3EBJTZM6VY2I"}

$ curl -X POST localhost:8080/articles -H 'Accept-Language: zh-CN' -d '{"title":"Hello","author":"me"}'
{"type":"about:blank","title":"请求错误","status":400,"detail":"请求体包含未知字段 author","instance":"/articles","request_id":"6L2DH34DPXGXKCBZQRPB45SSWT"}
```

访问日志（console 驱动，text 格式）：

```text
time=2026-12-10T23:32:55.817+08:00 level=INFO msg="http request" channel=access method=POST path=/articles status=422 bytes=287 duration=176.166µs request_id=DHVPE2MGTLIY4FSG7YGQWDO3JA
```

用 chi 时把中间件按同样的顺序 `r.Use(...)` 即可，见[中间件](#中间件)。没有匹配的路由时 `http.ServeMux` 返回纯文本，不是 Problem，见[路由没匹配上](#路由没匹配上)。

## 处理器

### Handle 和 WriteJSON

```go
r.Get("/articles/{id}", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
	a, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, ErrNotFound) {
		return mhttpx.NotFound(mlang.T(r.Context(), "Article not found"))
	}
	if err != nil {
		return err // 未知错误：返回 500，日志记录详情，响应里不暴露
	}
	return mhttpx.WriteJSON(w, http.StatusOK, a)
}))
```

- `Handle` 把 `HandlerFunc`（`func(w, r) error`）转成 `http.HandlerFunc`，返回的错误交给 `WriteError`。
- 边查边写的响应（如导出文件）写到一半出错时也直接返回错误：状态码已经发出，没法换成错误响应，`Handle` 用 Error 级别记录错误（客户端已经断开时是 Info），再用 `panic(http.ErrAbortHandler)` 中断连接。客户端得到连接错误（curl 的退出码是 18，内容很少、还没发出去时是 52），不会把没传完的内容当成完整的。
- `WriteJSON` 只在 `v` 无法编码成 JSON 时返回错误，这时什么都还没写，直接返回给 `Handle` 会得到 500；写响应体的错误（通常是客户端断开）忽略。

### 返回错误

`*Error` 是带状态码的错误：

```go
type Error struct {
	Status int    // HTTP 状态码，应该是 4xx 或 5xx，其他值按 500 处理
	Code   string // 业务错误码，写进 Problem 的 code，可以为空
	Detail string // 给客户端看的说明，写进 Problem 的 detail，调用方负责翻译
	Err    error  // 内部原因，只写日志，不返回给客户端
}
```

常用状态码有快捷函数 `BadRequest`、`Unauthorized`、`Forbidden`、`NotFound`、`Conflict`，其他用 `NewError(status, code, detail)`：

```go
e := mhttpx.Conflict(mlang.T(ctx, "Slug already exists"))
e.Code = "article.slug_exists" // 客户端按 code 判断，不要按 detail 文本判断
e.Err = err                    // 内部原因，只写日志
return e

return mhttpx.NewError(http.StatusTooManyRequests, "rate_limited", mlang.T(ctx, "Too many requests, try again later"))
```

`Detail` 给客户端看，用 `mlang.T` 写英文原文，按请求语言翻译。`*Error` 实现了 `Unwrap`，`errors.Is(e, ErrX)` 能找到 `Err`。

### WriteError 的规则

| 错误（用 `errors.As`、`errors.Is` 判断，包装过也可以） | 响应 |
| --- | --- |
| `*Error` | 它的 `Status`（不在 400~599 时按 500）、`Code`、`Detail` |
| `*mvalid.Error` | 422，`errors` 是字段错误列表 |
| `context.DeadlineExceeded`，如 [`Timeout`](#timeout) 设的截止时间到了 | 504，响应里不带任何错误信息 |
| 其他 | 500，响应里不带任何错误信息 |

日志用 [`ErrorLog`](#errorlog) 放进请求 ctx 的 logger 记录，没装 `ErrorLog` 时用 slog 的默认 logger。消息是 `http request failed`，字段有 `error`（`mlog.Err`）、`method`、`path`：

- 5xx 记 Error 日志；
- 客户端已经断开（请求的 ctx 已取消），错误是由此产生的 `context.Canceled` 时，没有人在等响应，只记 Info 日志；
- 4xx 的 `*Error` 带了 `Err` 时记 Debug 日志，方便排查；其他 4xx 不记录。

```text
time=2026-12-10T23:32:55.817+08:00 level=ERROR msg="http request failed" error.msg="db: connection refused" error.type=*errors.errorString method=GET path=/boom request_id=req-5
```

要写进 mlog 配置的输出、带上 `request_id`，装上 `mhttpx.ErrorLog(logger.Channel("http"))`，不用改进程的默认 logger。

### 路由没匹配上

路由没匹配上时由路由器自己响应，不经过 `Handle`：`http.ServeMux` 返回 `text/plain` 的 `404 page not found`，405 也是纯文本，和其他错误的格式不一样。用 chi 时可以把它们也写成 Problem：

```go
r := chi.NewRouter()
r.NotFound(func(w http.ResponseWriter, r *http.Request) {
	mhttpx.WriteProblem(w, r, mhttpx.Problem{Status: http.StatusNotFound})
})
r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET, PUT") // RFC 9110 要求 405 带 Allow 头，按实际路由计算
	mhttpx.WriteProblem(w, r, mhttpx.Problem{Status: http.StatusMethodNotAllowed})
})
```

- 设置了自己的 `MethodNotAllowed` 后 chi 不再写 `Allow` 头，要自己算：`app/router.go` 的 `methodNotAllowed` 用 `Mux.Match` 逐个方法检查当前路径。
- 先设置这两个再挂载子路由，子路由会继承。
- 用 `app` 包时已经设置好了。

### SSE 和流式响应

`http.Server` 的 `WriteTimeout`（用 `app` 包时是 `http.write_timeout`，默认 30s）从读完请求头算起，一直推送的响应到时间就断，处理器里写和 `Flush` 都不一定报错。所以先用 `http.ResponseController` 取消这个请求的写期限：

```go
r.Get("/events", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil { // 取消写期限
		return err
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done(): // 客户端断开
			return nil
		case t := <-tick.C:
			fmt.Fprintf(w, "data: %s\n\n", t.Format(time.RFC3339))
			if err := rc.Flush(); err != nil {
				return err
			}
		}
	}
}))
```

- 生成大文件之类有尽头的响应不要取消，改成够用的期限，如 `rc.SetWriteDeadline(time.Now().Add(10 * time.Minute))`，客户端不收数据时才不会一直占着连接。
- 装了 [`Timeout`](#timeout)（`http.request_timeout` 大于 0）时，`r.Context()` 到时间也会结束，上面的例子就停止推送；浏览器的 `EventSource` 会自动重连。
- WebSocket 接管了连接，写期限已经被 `net/http` 取消，不用处理。
- 用 `app` 包时，服务关停不会取消 `r.Context()`，处理器还要监听退出信号，否则每次发布都要等满 `http.shutdown_timeout`，见[长连接怎么退出](../app/README.md#长连接怎么退出)。

## 错误格式

响应头 `Content-Type: application/problem+json`。`type`、`title`、`status`、`detail`、`instance` 是 RFC 9457 的标准字段，`code`、`errors`、`errors_truncated`、`request_id` 是扩展字段：

```json
{
  "type": "about:blank",
  "title": "Conflict",
  "status": 409,
  "detail": "Order already paid",
  "instance": "/orders/7/pay",
  "code": "order.already_paid",
  "request_id": "KX4Z3B7Q2YH6NV5TJ2PMWRCD7A"
}
```

| 字段 | 说明 | 为空时 |
| --- | --- | --- |
| `type` | 标识错误类型的 URI | `about:blank` |
| `title` | 错误类型的简短说明 | 翻译后的 HTTP 状态文本，如 `Not Found`、`未找到` |
| `status` | HTTP 状态码 | 500 |
| `detail` | 这次错误的具体说明 | 不输出 |
| `instance` | 出错的请求 | 请求路径 |
| `code` | 业务错误码 | 不输出 |
| `errors` | 字段校验错误（`mvalid.FieldError`）：`field`、`rule`、`message`，最多 100 条 | 不输出 |
| `errors_truncated` | 是 `true` 时 `errors` 只是前 100 条，后面还有没列出的 | 不输出 |
| `request_id` | 请求 ID | 从 ctx 里取（见 [RequestID](#requestid)），没有时不输出 |

- 需要自定义 `type` 或 `title` 时，直接构造 `Problem` 调用 `WriteProblem(w, r, p)`，没填的字段按上表补上。
- 401 响应必须带 `WWW-Authenticate` 头（RFC 9110），响应头里还没有时 `WriteProblem` 设为 `Bearer`。
- `title` 的翻译见[翻译](#翻译)：mhttpx 自带常用状态码的中文标题，其他状态码输出英文。

## 请求体解析和校验

### ReadJSON、Bind 和 Decode

`ReadJSON` 只解码；`Bind`、`Decode` 解码后再用 [mvalid](../mvalid/README.md) 校验，`Decode` 返回新的值，`Bind` 解码到已有的值：

```go
in, err := mhttpx.Decode[CreateArticleInput](r) // 解码 + 校验
```

```go
var in CreateArticleInput
err := mhttpx.Bind(r, &in) // 同上
```

```go
var in service.CreateInput
err := mhttpx.ReadJSON(r, &in) // 只解码，校验在 biz 里做
```

- 请求体按 JSON 解码，不允许未知字段，最大 `MaxBodyBytes`（1 MiB），只能有一个 JSON 值（后面只能有空白）。
- 字符串里不能有空字符（JSON 里写作 `\u0000`）：文字里用不到它，PostgreSQL 也存不了。查询参数、表单等不经这里解码的数据，要写进库时自己检查。
- `Bind`、`Decode` 解码到结构体（`v` 是指向结构体的指针）后用 `mvalid.Validate` 校验；map、切片等只解码不校验。
- 输入要给多个入口（HTTP、命令行、队列等）共用时，把校验写在业务层（如模块的 `biz`），HTTP 处理器用 `ReadJSON`，不用校验两遍。
- `v` 不是非 nil 指针是调用方的错误，原样返回 `*json.InvalidUnmarshalError`，`WriteError` 按 500 处理。

请求体有问题时返回 400 的 `*Error`，`Detail` 已用 `mlang.T` 翻译，原始错误放在 `Err`：

| 请求体 | detail |
| --- | --- |
| 空、只有空白、`r.Body` 为 nil | `Request body is empty` |
| 不是合法 JSON、被截断、后面还有数据 | `Request body is not valid JSON` |
| 有结构体里没有的字段 | `Request body contains unknown field author`；嵌套的字段写完整路径，如 `author.nick`、`items[1].qty` |
| 字段类型不对，如 `{"age":"ten"}` | `Field age has an invalid type`；数组元素和校验错误一样写成 `tags[0]`、`items[1].sku` |
| 字符串里有空字符 `\u0000` | `Request body must not contain the NUL character (U+0000)` |
| 超过 `MaxBodyBytes` | `Request body must not exceed 1048576 bytes` |
| 其他，如顶层类型不对（结构体收到数组）、读请求体出错 | `Request body is invalid` |

### 校验

校验规则、字段名、自定义规则和提示语见 [mvalid](../mvalid/README.md)。校验不通过时 `Bind`、`Decode`、`mvalid.Validate` 都返回 `*mvalid.Error`，处理器直接返回，`WriteError` 写成 422。切片字段在 `dive` 前先写 `max`，见 [mvalid：切片](../mvalid/README.md#切片)。

查询参数、路径参数等不在请求体里的数据，自己填到结构体里再用 `mvalid.Validate` 校验：

```go
type ListArticlesQuery struct {
	Page int    `json:"page" validate:"gte=1"`
	Sort string `json:"sort" validate:"omitempty,oneof=created_at title"`
}

q := ListArticlesQuery{Page: 1, Sort: r.URL.Query().Get("sort")}
if s := r.URL.Query().Get("page"); s != "" {
	page, err := strconv.Atoi(s)
	if err != nil {
		return mhttpx.BadRequest(mlang.T(r.Context(), "page must be a number"))
	}
	q.Page = page
}
if err := mvalid.Validate(r.Context(), q); err != nil {
	return err
}
```

## 翻译

Problem 的 `title`、请求体错误的 `detail`、鉴权错误都用 `mlang.T` 翻译（校验提示语由 mvalid 翻译，见 [mvalid](../mvalid/README.md#翻译)），语言由 ctx 决定，所以请求要先经过 `Translator.Middleware`。ctx 里没有 `Translator` 时输出英文原文。

mhttpx 自带中文翻译（`zh-CN.toml`），用 `TranslationsFS()` 取。按"框架 → 模块 → 项目"的顺序加载时最先加载它，模块和项目的翻译文件可以覆盖同一条原文：

```go
for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS(), articleFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

比如项目里想换个说法，在项目的 `translations/zh-CN.toml` 里写同一条原文：

```toml
["Request body is empty"]
other = "请提交请求体"
```

自带的翻译包括：

- 常用 HTTP 状态标题：400、401、403、404、405、408、409、413、415、422、429、500、501、502、503、504；
- 请求体错误和鉴权错误的说明。

其他语言由项目自己翻译，原文见 `translations/zh-CN.toml`。状态标题的原文是 `http.StatusText` 的返回值，不是字符串字面量，`mlang/extract` 提取不到，要手工写进翻译文件。

## 中间件

推荐的顺序：

```go
r.Use(mhttpx.RequestID) // 请求 ID：响应头、ctx、日志字段
r.Use(tr.Middleware)    // 语言协商：之后写的错误响应才有对应语言
r.Use(mhttpx.AccessLog(logger.Channel("access")))
r.Use(mhttpx.Recoverer(logger.Channel("http")))
r.Use(mhttpx.ErrorLog(logger.Channel("http"))) // WriteError 记错误日志用的 logger
r.Use(mhttpx.Timeout(30 * time.Second))
```

- `AccessLog`、`Recoverer` 要放在 `RequestID` 之后，日志才带 `request_id`；并且要用 mlog 包创建的 logger，它才会读 ctx 里的字段。
- `AccessLog` 放在 `Recoverer` 之前，才能记录到 panic 后返回的 500。
- 鉴权和租户中间件放在这些之后，见[鉴权](#鉴权)；它们认出的租户、用户用 [`WithLogAttrs`](#withlogattrs) 加进日志。

### RequestID

- 请求头 `X-Request-ID` 合法时沿用：1~128 个字符，只包含 `A-Z`、`a-z`、`0-9`、`-`、`_`、`.`。上游网关生成的请求 ID 因此能串起网关和服务的日志。
- 否则用 `crypto/rand.Text` 生成一个 26 个字符的随机 ID，如 `KX4Z3B7Q2YH6NV5TJ2PMWRCD7A`。
- 写回响应头 `X-Request-ID`；放进 ctx，用 `RequestIDFromContext` 取，`WriteProblem` 用它填 `request_id`；用 `mlog.WithAttrs` 加上日志字段 `request_id`。

### AccessLog

`AccessLog(l)` 在每个请求处理完后用 `l` 记录一条 Info 日志，消息是 `http request`，字段有 `method`、`path`、`status`、`bytes`、`duration`，还有处理请求时用 [`WithLogAttrs`](#withlogattrs) 加的字段。处理器什么都没写时 `status` 是 200。响应没写完连接就被中断时带上 `aborted=true`，这时 `status` 是已经发出的状态码，还没写响应的是 0。`l` 为 nil 时用 `slog.Default()`。

处理时间超过 `http.Server` 的 `WriteTimeout` 时，写期限已经过了，客户端收不到完整的响应，`status` 却是处理器写下的状态码。这条日志因此改用 Warn 级别，带上 `write_timeout_exceeded=true`。处理器用 `http.ResponseController` 改过写期限（如 SSE）或接管了连接（如 WebSocket）的请求不判断。

### Recoverer

`Recoverer(l)` 捕获处理器的 panic：

- 用 `l` 记录一条 Error 日志，消息是 `http handler panic`，`panic` 字段（`mlog.Recovered`）里有 panic 值、类型和调用栈，同样带上用 [`WithLogAttrs`](#withlogattrs) 加的字段；
- 还没写响应时写 500 Problem；已经开始写响应时改抛 `http.ErrAbortHandler`，由 `net/http` 中断连接，客户端因此知道响应没传完；
- `http.ErrAbortHandler`（包括包装过的）是标准库中止请求的约定，不记录，继续往上抛。

`l` 为 nil 时用 `slog.Default()`。

`AccessLog` 和 `Recoverer` 包装了 `http.ResponseWriter`，包装后仍然支持 `http.Flusher`、`http.Hijacker` 和 `http.ResponseController`，SSE、WebSocket 照常可用，SSE 要先取消写期限，见 [SSE 和流式响应](#sse-和流式响应)。

### WithLogAttrs

租户、用户这类字段要到里层的中间件才知道。用 `mlog.WithAttrs` 加的话，只有里层的日志带上，因为里层换的 ctx 传不回外层的 `AccessLog` 和 `Recoverer`。改用 `WithLogAttrs`，这次请求之后的日志和外层的这两种日志都带上：

```go
func requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := verify(r) // 业务自己的鉴权
		if err != nil {
			mhttpx.WriteError(w, r, err)
			return
		}
		ctx := mhttpx.WithLogAttrs(r.Context(), slog.String("user_id", u.ID))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
```

多次调用是追加，同名字段会重复出现。外面没有 `AccessLog`、`Recoverer` 时和 `mlog.WithAttrs` 相同。

### ErrorLog

`ErrorLog(l)` 把 `l` 放进请求的 ctx，之后 `WriteError`（包括 `Handle` 出错时）用它记录错误日志，见 [WriteError 的规则](#writeerror-的规则)。没装它或 `l` 为 nil 时 `WriteError` 用 `slog.Default()`。一个进程里有几个服务、各自用自己的 logger 时，不用为了它改进程的默认 logger。

### Timeout

`Timeout(d)` 只给请求的 ctx 设置截止时间，不中断处理器，也不写响应。处理器调用数据库、Redis 等时要传 `r.Context()`，到时间后这些调用返回 `context.DeadlineExceeded`，处理器把错误返回即可，`WriteError` 写成 504。

能不能按时返回要看被调用的驱动：SQL Server 的驱动在网络挂起时会继续等服务器，要在连接串里加 `connection timeout`，见 [mdb：SQL Server](../mdb/README.md#sql-server)。

## 健康检查

```go
mux.Handle("GET /healthz", mhttpx.Health(nil)) // 存活：进程活着就返回 200
mux.Handle("GET /readyz", mhttpx.Health(map[string]mhttpx.Check{ // 就绪：依赖的服务都可用才返回 200
	"db":    func(ctx context.Context) error { return db.PingContext(ctx) },
	"redis": func(ctx context.Context) error { return rdb.Ping(ctx).Err() },
}))
```

- 检查并发执行，每项最多 2 秒；超时、返回错误、panic 都算失败。检查函数不理会 ctx 时也会在 2 秒后返回。
- 全部通过返回 200，否则返回 503，`Content-Type: application/json`：

```json
{"status":"ok","checks":{"db":"ok","redis":"ok"}}
```

```json
{"status":"fail","checks":{"db":"ok","redis":"dial tcp 127.0.0.1:6379: connect: connection refused"}}
```

- `checks` 为空（包括 nil）时总是返回 200 `{"status":"ok","checks":{}}`，用作存活检查；`app` 包的 `/healthz` 就是这样，`/readyz` 检查数据库和 Redis。
- 失败项的值是错误文本，可能含内部地址，健康检查地址不要对公网开放。
- `checks` 在创建时复制一份，之后修改原 map 不影响；有 nil 检查函数时 `Health` panic。

## 静态文件

小项目的页面、图片可以跟着程序一起发布，不用另外装 Nginx。把文件放在模块目录的 `public/` 下，编译时嵌进程序，在模块的 `Routes` 里挂上：

```go
//go:embed public
var public embed.FS

func Module() app.Module {
	pub, _ := fs.Sub(public, "public") // 目录名是合法路径，不会出错
	return app.Module{
		Name: "web",
		Routes: func(r chi.Router, _ *app.App) {
			r.Handle("/static/*", mhttpx.Static("/static/", pub))
		},
	}
}
```

`public/a.css` 的地址是 `/static/a.css`，`public/index.html` 的地址是 `/static/`。

- `prefix` 是完整的请求路径前缀，以 `/` 开头和结尾；挂在 `r.Route("/admin", ...)` 里面时要写成 `/admin/static/`。不带结尾的 `/static` 匹配不上路由，是 404。
- 访问目录时返回里面的 `index.html`；没有时返回 404，不列出目录里的文件。目录的地址少了结尾的 `/` 时跳转过去。
- 404、405 和别的错误一样写成 Problem。只接受 `GET`、`HEAD`，支持范围请求（`Range`）。
- 不做单页应用的回退（路径找不到文件时返回 `index.html`）：前端用 hash 路由，如 `/#/users`。

### 读磁盘上的目录

改了文件不想重新编译时，把 `pub` 换成 `os.DirFS("public")`，目录相对启动时的工作目录。上线时要把目录一起带上：生成的 `Dockerfile` 只复制程序、`config`、`translations` 和 `runtime`，要自己加一行 `COPY`。目录里的文件都能被访问到，包括 `.env` 这样以点开头的，不要放不公开的文件。

### 挂在根路径

静态文件放在 `/` 下时用 `r.Method` 只接 `GET`：

```go
r.Method(http.MethodGet, "/*", mhttpx.Static("/", pub))
```

别的模块的路由和 `/healthz` 更具体，仍然优先。不要用 `r.Handle("/*", ...)`：它接所有方法，别的接口方法不对时本来返回 405，会变成 404。

### 缓存

响应头默认是 `Cache-Control: no-cache`：浏览器可以缓存，每次用之前先问一下，文件没变时返回 304，不重新下载，发了新版本也马上生效。判断有没有变，磁盘上的文件用 `Last-Modified`；嵌入的文件没有修改时间，用内容的哈希作 `ETag`，第一次访问时算好。

文件名里带哈希的文件（如前端打包出的 `assets/app.3f2a1b.js`）内容不会变，可以让浏览器一直用缓存。用中间件先设置 `Cache-Control`，`Static` 会沿用，返回错误时会去掉：

```go
h := mhttpx.Static("/static/", pub)
r.Handle("/static/*", h)
r.With(func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		next.ServeHTTP(w, r)
	})
}).Handle("/static/assets/*", h)
```

### 用 app 包时要注意

- 配置了 `tenant` 且 `required: true` 时，静态文件的请求没带租户也是 400，见 [app 的租户](../app/README.md#租户)。
- 一次下载超过 `http.write_timeout`（默认 30 秒）会被断开，见 [http 段](../app/README.md#http-段)。大文件和访问量大的文件放到 Nginx、对象存储或 CDN。

## 鉴权

本包只定义接口，不管令牌怎么签发、怎么校验：

| 名称 | 说明 |
| --- | --- |
| `Authenticator` | 从请求里识别身份；`AuthenticatorFunc` 让普通函数实现它 |
| `Account` | 识别出的身份：`ID`、`TenantID`、`Claims`；只表示"这次请求是谁"，不是业务里的用户实体 |
| `Authenticate(a)` | 中间件：用 `a` 识别身份，识别出来就放进 ctx；没带凭证时直接放行 |
| `RequireAuth` | 中间件：ctx 里没有身份时响应 401，放在 `Authenticate` 之后 |
| `AccountFromContext(ctx)` | 处理器里取身份 |
| `BearerAuthenticator(verify)` | 示例：从 `Authorization: Bearer <token>` 取令牌交给 `verify` |

### Authenticator 的约定

`Authenticate(r) (*Account, error)` 按情况返回，`Authenticate` 中间件据此处理：

| `Authenticator` 返回 | 中间件的处理 |
| --- | --- |
| `nil, nil`：没带凭证 | 放行，ctx 里没有身份 |
| `*Account, nil` | 身份放进 ctx，放行 |
| `ErrUnauthenticated`（可以包装）：凭证错误、过期、被吊销 | 401，detail 是 `Invalid credentials`，`WWW-Authenticate: Bearer error="invalid_token"`（RFC 6750） |
| `*Error` | 按它的状态码响应 |
| 其他错误，如鉴权服务不可用 | 500，记录日志 |

`RequireAuth` 拒绝时也是 401，detail 是 `Authentication required`，`WWW-Authenticate: Bearer`。

### BearerAuthenticator

```go
auth := mhttpx.BearerAuthenticator(func(ctx context.Context, token string) (*mhttpx.Account, error) {
	s, err := sessions.Get(ctx, token)
	if errors.Is(err, ErrSessionNotFound) {
		return nil, mhttpx.ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	return &mhttpx.Account{ID: s.UserID, TenantID: s.TenantID}, nil
})
r.Use(mhttpx.Authenticate(auth))
r.With(mhttpx.RequireAuth).Get("/me", meHandler)
```

- 没有 `Authorization` 头或不是 Bearer 方式（不区分大小写）时返回 `nil, nil`，可以和其他方式组合；`Bearer` 后面是空的时返回 `ErrUnauthenticated`。
- `verify` 在令牌无效时应返回 `ErrUnauthenticated`；返回 nil 身份也按令牌无效处理。
- `verify` 为 nil 时 `BearerAuthenticator` panic。

### 和 tenant 一起用

身份里的 `TenantID` 是用户所属的租户。请求头、子域名里的租户是客户端随意填的，只能用来选租户，要由鉴权后的中间件确认用户属于这个租户，再用 `mtenant.WithID` 换成身份里的租户。这个中间件放在 `Authenticate` 之后：

```go
// tenantFromAccount 用登录身份里的租户；请求里也带了租户时先检查两者一致。
func tenantFromAccount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		p, ok := mhttpx.AccountFromContext(ctx)
		if !ok || p.TenantID == "" {
			next.ServeHTTP(w, r)
			return
		}
		if id, err := mtenant.ID(ctx); err == nil && id != p.TenantID {
			mhttpx.WriteError(w, r, mhttpx.Forbidden("tenant mismatch")) // 请求的租户不是用户所属的租户
			return
		}
		next.ServeHTTP(w, r.WithContext(mtenant.WithID(ctx, p.TenantID)))
	})
}

r.Use(mtenant.Middleware([]mtenant.Resolver{mtenant.Header(mtenant.Key)}))
r.Use(mhttpx.Authenticate(auth))
r.Use(tenantFromAccount)
```

## 不做的事

| 不做 | 原因和替代办法 |
| --- | --- |
| 权限和角色授权 | 由业务按 `Account.Claims` 或自己的权限模块判断，拒绝时返回 `Forbidden` |
| 用户模块、登录、JWT 解析 | 只定义 `Authenticator` 接口，令牌的签发和校验由业务实现 |
| 响应缓存 | 需要时在业务里用 `mcache` 包 |
| cookie 登录的 CSRF 校验 | 只考虑 Bearer 令牌；用 cookie 登录时自己加 CSRF 中间件 |
| 静态文件的目录列表、单页应用的回退、压缩 | 前端用 hash 路由；压缩交给前面的网关或 CDN |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrUnauthenticated` | `Authenticator` 返回它表示凭证无效，`Authenticate` 响应 401 |
| `*Error` | 带状态码的错误；`Bind`、`Decode` 在请求体有问题时返回 400 的 `*Error` |
| `*mvalid.Error` | `Bind`、`Decode` 校验不通过，见 [mvalid](../mvalid/README.md) |

`ErrUnauthenticated` 用 `errors.Is` 判断，另外两个用 `errors.As`：

```go
var ve *mvalid.Error
if errors.As(err, &ve) {
	for _, f := range ve.Fields {
		fmt.Println(f.Field, f.Rule, f.Message)
	}
}
```

调用方的编程错误会 panic：`BearerAuthenticator(nil)`、`Health` 的检查函数是 nil、`Static` 的 `prefix` 不以 `/` 开头和结尾或 `fsys` 是 nil。本包自己的错误文本都以 `mhttpx:` 开头（原样返回的 `*json.InvalidUnmarshalError` 和 mvalid 的错误除外），如 `mhttpx: status 404: Article not found`。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Handle(h) http.HandlerFunc` | 包装返回 `error` 的处理器，出错时用 `WriteError` 写响应 |
| `HandlerFunc` | `func(w, r) error` |
| `WriteJSON(w, status, v) error` | 编码成 JSON 写出，只在无法编码时返回错误 |
| `WriteError(w, r, err)` | 按规则把错误写成 Problem，5xx 记日志 |
| `WriteProblem(w, r, p)` | 填默认值后写出 `Problem` |
| `Problem` | 错误响应体，`Errors` 是 `[]mvalid.FieldError` |
| `Error`、`NewError(status, code, detail)` | 带状态码的错误 |
| `BadRequest`、`Unauthorized`、`Forbidden`、`NotFound`、`Conflict` | 创建 400、401、403、404、409 的 `*Error` |
| `Bind(r, v) error`、`Decode[T](r) (T, error)` | 解码 JSON 请求体，再用 mvalid 校验 |
| `ReadJSON(r, v) error` | 只解码 JSON 请求体，不校验 |
| `MaxBodyBytes` | 请求体最大字节数，1 MiB |
| `TranslationsFS() fs.FS` | 自带的翻译文件，交给 `mlang.Translator.Load` |
| `RequestID`、`RequestIDFromContext(ctx)` | 请求 ID 中间件，取 ctx 里的请求 ID |
| `AccessLog(l)` | 访问日志中间件 |
| `Recoverer(l)` | panic 恢复中间件 |
| `WithLogAttrs(ctx, attrs...) context.Context` | 给这次请求的日志加字段，外层的访问日志和 panic 日志也带上 |
| `ErrorLog(l)` | 把 `WriteError` 记日志用的 logger 放进 ctx 的中间件 |
| `Timeout(d)` | 设置 ctx 截止时间的中间件 |
| `Health(checks) http.Handler`、`Check` | 健康检查处理器和检查函数 |
| `Static(prefix, fsys) http.Handler` | 静态文件处理器，`fsys` 是嵌入的文件或 `os.DirFS` |
| `Authenticator`、`AuthenticatorFunc`、`Account` | 鉴权接口和身份 |
| `Authenticate(a)`、`RequireAuth` | 鉴权中间件 |
| `AccountFromContext(ctx)` | 取 ctx 里的身份 |
| `BearerAuthenticator(verify)` | Bearer 令牌的 `Authenticator` 示例 |
| `ErrUnauthenticated` | 凭证无效 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mhttpx
```

## 测试

```bash
go test ./mhttpx/...
```

`example_test.go` 里的 `ExampleHandle`、`ExampleDecode`、`ExampleWriteError`、`ExampleStatic`、`ExampleBearerAuthenticator` 带 `// Output:`，会作为测试运行，输出和文档保持一致。

`TestTranslationsComplete` 检查 `translations/zh-CN.toml` 和代码一致：代码里每条 `mlang.T` 原文都有非空翻译，翻译文件里每条消息要么是代码里的原文，要么是 HTTP 状态文本。改了或新增提示语时，同时改翻译文件。

业务处理器用 `httptest` 测试，不用启动服务；ctx 里没有 `Translator` 时提示语是英文原文，直接断言即可：

```go
h := mhttpx.Handle(createArticle)
rec := httptest.NewRecorder()
h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/articles", strings.NewReader(`{}`)))

assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
var p mhttpx.Problem
require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
assert.Equal(t, []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title is required"}}, p.Errors)
```
