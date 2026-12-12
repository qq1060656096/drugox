# httpx

简体中文 | [English](README.en.md)

`httpx` 包给 HTTP 处理器提供统一的写法：处理器直接 `return err`，错误按 [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457)（problem details）写成 JSON；JSON 请求体绑定后用 [validator](https://github.com/go-playground/validator) 校验，提示语多语言。另外有请求 ID、访问日志、panic 恢复、超时这几个常用中间件，一个健康检查处理器，以及鉴权中间件的接口和一个 Bearer Token 示例。

```go
import "github.com/qq1060656096/drugox/httpx"
```

业务代码最常用的是这几个：

| 名称 | 用途 | Drupal |
| --- | --- | --- |
| `Handle(h)` | 包装返回 `error` 的处理器，出错时写 Problem 响应 | `ExceptionJsonSubscriber` |
| `NotFound(detail)`、`Conflict(detail)` 等 | 带状态码的错误 | `NotFoundHttpException` 等 |
| `Decode[T](r)`、`Bind(r, &v)` | 解码 JSON 请求体并校验 | REST 反序列化 + 实体约束校验 |
| `WriteJSON(w, status, v)` | 写 JSON 响应 | `JsonResponse` |

中间件和处理器都是标准库形态（`func(http.Handler) http.Handler`、`http.Handler`），`http.ServeMux`、chi 等路由都能直接用，本包不依赖 chi。

用 `app` 包启动的项目不用自己装配：`app` 已经设好 slog 默认 logger、最先加载 httpx 的翻译，按[推荐的顺序](#中间件)装好中间件，把 404、405 也写成 Problem，并注册了 `/healthz`、`/readyz`。模块里直接用 `Handle`、`Decode`、`*Error` 这些就行。下面的[快速开始](#快速开始)是不用 `app`、单独使用 httpx 的写法。

本包不做用户模块、登录、JWT 解析，也不做权限和角色授权、响应缓存。

## 特点

- **处理器直接返回错误**：`Handle` 包装 `func(w, r) error`，错误交给 `WriteError` 统一写响应，不用每个处理器自己拼错误 JSON。
- **统一的错误格式**：所有错误响应都是 `application/problem+json`，标准字段之外加了业务错误码 `code`、字段错误 `errors` 和 `request_id`。
- **内部错误不外泄**：不认识的错误一律 500，响应里不带错误信息；`*Error` 的内部原因 `Err` 只写日志。5xx 自动记日志。
- **严格的请求体解析**：未知字段、多个 JSON 值、超过 1 MiB 都返回 400，说明告诉客户端具体哪里不对。
- **校验提示语多语言**：字段名用 json 标签名（`author.name`、`items[0].sku`），提示语用 `mlang.T` 翻译，自带中文翻译。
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
	in, err := httpx.Decode[CreateArticleInput](r) // 绑定 + 校验
	if err != nil {
		return err // 请求体有问题返回 400，校验失败返回 422
	}
	return httpx.WriteJSON(w, http.StatusCreated, in)
}

func run() error {
	src, err := config.Load("config.yaml")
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
	slog.SetDefault(logger.Slog()) // WriteError 用默认 logger 记录 5xx

	var langCfg mlang.Config
	if err := src.Decode("lang", &langCfg); err != nil {
		return err
	}
	tr, err := mlang.New(langCfg)
	if err != nil {
		return err
	}
	if err := tr.Load(httpx.TranslationsFS()); err != nil { // 最先加载 httpx 自带的翻译
		return err
	}

	mux := http.NewServeMux()
	mux.Handle("POST /articles", httpx.Handle(createArticle))
	mux.Handle("GET /healthz", httpx.Health(nil))
	mux.Handle("GET /readyz", httpx.Health(map[string]httpx.Check{
		"db": func(ctx context.Context) error { return db.PingContext(ctx) },
	}))

	// 从里往外包，请求经过的顺序是 RequestID → 语言协商 → AccessLog → Recoverer → Timeout → mux
	var h http.Handler = mux
	h = httpx.Timeout(30 * time.Second)(h)
	h = httpx.Recoverer(logger.Channel("http"))(h)
	h = httpx.AccessLog(logger.Channel("access"))(h)
	h = tr.Middleware(h)
	h = httpx.RequestID(h)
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
r.Get("/articles/{id}", httpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
	a, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, ErrNotFound) {
		return httpx.NotFound(mlang.T(r.Context(), "Article not found"))
	}
	if err != nil {
		return err // 未知错误：返回 500，日志记录详情，响应里不暴露
	}
	return httpx.WriteJSON(w, http.StatusOK, a)
}))
```

- `Handle` 把 `HandlerFunc`（`func(w, r) error`）转成 `http.HandlerFunc`，返回的错误交给 `WriteError`。
- 已经开始写响应后不要再返回错误，否则错误响应会接在已写的内容后面。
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
e := httpx.Conflict(mlang.T(ctx, "Slug already exists"))
e.Code = "article.slug_exists" // 客户端按 code 判断，不要按 detail 文本判断
e.Err = err                    // 内部原因，只写日志
return e

return httpx.NewError(http.StatusTooManyRequests, "rate_limited", mlang.T(ctx, "Too many requests, try again later"))
```

`Detail` 给客户端看，用 `mlang.T` 写英文原文，按请求语言翻译。`*Error` 实现了 `Unwrap`，`errors.Is(e, ErrX)` 能找到 `Err`。

### WriteError 的规则

| 错误（用 `errors.As` 判断，包装过也可以） | 响应 |
| --- | --- |
| `*Error` | 它的 `Status`（不在 400~599 时按 500）、`Code`、`Detail` |
| `*ValidationError` | 422，`errors` 是字段错误列表 |
| 其他 | 500，响应里不带任何错误信息 |

日志用 slog 的默认 logger 记录，消息是 `http request failed`，字段有 `error`（`mlog.Err`）、`method`、`path`：

- 5xx 用 `slog.ErrorContext` 记录；
- 4xx 的 `*Error` 带了 `Err` 时用 `slog.DebugContext` 记录，方便排查；其他 4xx 不记录。

```text
time=2026-12-10T23:32:55.817+08:00 level=ERROR msg="http request failed" error.msg="db: connection refused" error.type=*errors.errorString method=GET path=/boom request_id=req-5
```

要写进 mlog 配置的输出、带上 `request_id`，启动时 `slog.SetDefault(logger.Slog())`。

### 路由没匹配上

路由没匹配上时由路由器自己响应，不经过 `Handle`：`http.ServeMux` 返回 `text/plain` 的 `404 page not found`，405 也是纯文本，和其他错误的格式不一样。用 chi 时可以把它们也写成 Problem：

```go
r := chi.NewRouter()
r.NotFound(func(w http.ResponseWriter, r *http.Request) {
	httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusNotFound})
})
r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET, PUT") // RFC 9110 要求 405 带 Allow 头，按实际路由计算
	httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusMethodNotAllowed})
})
```

- 设置了自己的 `MethodNotAllowed` 后 chi 不再写 `Allow` 头，要自己算：`app/router.go` 的 `methodNotAllowed` 用 `Mux.Match` 逐个方法检查当前路径。
- 先设置这两个再挂载子路由，子路由会继承。
- 用 `app` 包时已经设置好了。

## 错误格式

响应头 `Content-Type: application/problem+json`。`type`、`title`、`status`、`detail`、`instance` 是 RFC 9457 的标准字段，`code`、`errors`、`request_id` 是扩展字段：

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
| `errors` | 字段校验错误：`field`、`rule`、`message` | 不输出 |
| `request_id` | 请求 ID | 从 ctx 里取（见 [RequestID](#requestid)），没有时不输出 |

- 需要自定义 `type` 或 `title` 时，直接构造 `Problem` 调用 `WriteProblem(w, r, p)`，没填的字段按上表补上。
- 401 响应必须带 `WWW-Authenticate` 头（RFC 9110），响应头里还没有时 `WriteProblem` 设为 `Bearer`。
- `title` 的翻译见[翻译](#翻译)：httpx 自带常用状态码的中文标题，其他状态码输出英文。

## 请求体绑定和校验

### Bind 和 Decode

两种写法等价，`Decode` 返回新的值，`Bind` 解码到已有的值：

```go
in, err := httpx.Decode[CreateArticleInput](r)
```

```go
var in CreateArticleInput
err := httpx.Bind(r, &in)
```

- 请求体按 JSON 解码，不允许未知字段，最大 `MaxBodyBytes`（1 MiB），只能有一个 JSON 值（后面只能有空白）。
- 解码到结构体（`v` 是指向结构体的指针）后用 `Validate` 校验；map、切片等只解码不校验。
- `v` 不是非 nil 指针是调用方的错误，原样返回 `*json.InvalidUnmarshalError`，`WriteError` 按 500 处理。

请求体有问题时返回 400 的 `*Error`，`Detail` 已用 `mlang.T` 翻译，原始错误放在 `Err`：

| 请求体 | detail |
| --- | --- |
| 空、只有空白、`r.Body` 为 nil | `Request body is empty` |
| 不是合法 JSON、被截断、后面还有数据 | `Request body is not valid JSON` |
| 有结构体里没有的字段 | `Request body contains unknown field author` |
| 字段类型不对，如 `{"age":"ten"}` | `Field age has an invalid type` |
| 超过 `MaxBodyBytes` | `Request body must not exceed 1048576 bytes` |
| 其他，如顶层类型不对（结构体收到数组）、读请求体出错 | `Request body is invalid` |

### 校验规则

结构体字段用 `validate` 标签写规则，语法见 [validator 文档](https://pkg.go.dev/github.com/go-playground/validator/v10)：

```go
type CreateArticleInput struct {
	Title  string   `json:"title" validate:"required,max=200"`
	Email  string   `json:"email" validate:"omitempty,email"`
	Status string   `json:"status" validate:"oneof=draft published"`
	Tags   []string `json:"tags" validate:"max=5,dive,min=1"`
	Author Author   `json:"author"`
}
```

- 字段名用 json 标签名，嵌套字段如 `author.name`、`items[0].sku`；json 标签是 `-` 或没写名字时用 Go 字段名。
- 开启了 `WithRequiredStructEnabled`：结构体类型的字段也可以用 `required`。
- 校验不通过返回 `*ValidationError`，`Fields` 是每个没通过的字段，`WriteError` 写成 422。

查询参数、路径参数等不在请求体里的数据，自己填到结构体里再用 `Validate` 校验：

```go
type ListArticlesQuery struct {
	Page int    `json:"page" validate:"gte=1"`
	Sort string `json:"sort" validate:"omitempty,oneof=created_at title"`
}

q := ListArticlesQuery{Page: 1, Sort: r.URL.Query().Get("sort")}
if s := r.URL.Query().Get("page"); s != "" {
	page, err := strconv.Atoi(s)
	if err != nil {
		return httpx.BadRequest(mlang.T(r.Context(), "page must be a number"))
	}
	q.Page = page
}
if err := httpx.Validate(r.Context(), q); err != nil {
	return err
}
```

`Validate` 的参数不是结构体（或指向结构体的指针）时返回 `*validator.InvalidValidationError`。

### 自定义规则

`Validator()` 返回 `Bind`、`Validate` 共用的 `*validator.Validate`，在启动时注册规则：

```go
err := httpx.Validator().RegisterValidation("slug", func(fl validator.FieldLevel) bool {
	return slugRE.MatchString(fl.Field().String())
})
```

自定义规则的提示语是 `{{.Field}} is invalid`，如 `slug is invalid`。

### 提示语

这些规则有专门的提示语，其他规则（包括自定义规则）用 `{{.Field}} is invalid`：

| 规则 | 提示语（英文原文） |
| --- | --- |
| `required` | `{{.Field}} is required` |
| `email`、`url`、`uuid` | `{{.Field}} must be a valid email address`、`... a valid URL`、`... a valid UUID` |
| `min`、`gte` | `{{.Field}} must be at least {{.Param}}` |
| `max`、`lte` | `{{.Field}} must be at most {{.Param}}` |
| `len` | `{{.Field}} must be equal to {{.Param}}` |
| `gt`、`lt` | `{{.Field}} must be greater than {{.Param}}`、`... less than {{.Param}}` |
| `oneof` | `{{.Field}} must be one of: {{.Param}}`，选项用 `, ` 连接 |
| `numeric` | `{{.Field}} must be a number` |
| `alphanum` | `{{.Field}} must contain only letters and numbers` |
| `datetime` | `{{.Field}} must be a date/time in the format {{.Param}}` |

`min`、`max`、`len`、`gte`、`lte`、`gt`、`lt` 按字段类型用不同的提示语：上表是数值的；字符串比较长度，如 `{{.Field}} length must be at least {{.Param}}`；切片、数组、map 比较元素个数，如 `{{.Field}} item count must be at most {{.Param}}`。

模板数据 `Field` 是字段名（如 `author.name`），`Param` 是规则参数（如 `max=200` 的 `200`）。

## 翻译

Problem 的 `title`、请求体错误的 `detail`、校验提示语、鉴权错误都用 `mlang.T` 翻译，语言由 ctx 决定，所以请求要先经过 `Translator.Middleware`。ctx 里没有 `Translator` 时输出英文原文。

httpx 自带中文翻译（`zh-CN.toml`），用 `TranslationsFS()` 取。按"框架 → 模块 → 项目"的顺序加载时最先加载它，模块和项目的翻译文件可以覆盖同一条原文：

```go
for _, fsys := range []fs.FS{httpx.TranslationsFS(), articleFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

比如项目里想换个说法，在项目的 `translations/zh-CN.toml` 里写同一条原文：

```toml
["{{.Field}} is required"]
other = "请填写 {{.Field}}"
```

自带的翻译包括：

- 常用 HTTP 状态标题：400、401、403、404、405、408、409、413、415、422、429、500、501、502、503、504；
- 请求体错误和鉴权错误的说明；
- 上面列出的所有校验提示语。

其他语言由项目自己翻译，原文见 `translations/zh-CN.toml`。状态标题的原文是 `http.StatusText` 的返回值，不是字符串字面量，`mlang/extract` 提取不到，要手工写进翻译文件。

## 中间件

推荐的顺序：

```go
r.Use(httpx.RequestID) // 请求 ID：响应头、ctx、日志字段
r.Use(tr.Middleware)   // 语言协商：之后写的错误响应才有对应语言
r.Use(httpx.AccessLog(logger.Channel("access")))
r.Use(httpx.Recoverer(logger.Channel("http")))
r.Use(httpx.Timeout(30 * time.Second))
```

- `AccessLog`、`Recoverer` 要放在 `RequestID` 之后，日志才带 `request_id`；并且要用 mlog 包创建的 logger，它才会读 ctx 里的字段。
- `AccessLog` 放在 `Recoverer` 之前，才能记录到 panic 后返回的 500。
- 鉴权和租户中间件放在这些之后，见[鉴权](#鉴权)。

### RequestID

- 请求头 `X-Request-ID` 合法时沿用：1~128 个字符，只包含 `A-Z`、`a-z`、`0-9`、`-`、`_`、`.`。上游网关生成的请求 ID 因此能串起网关和服务的日志。
- 否则用 `crypto/rand.Text` 生成一个 26 个字符的随机 ID，如 `KX4Z3B7Q2YH6NV5TJ2PMWRCD7A`。
- 写回响应头 `X-Request-ID`；放进 ctx，用 `RequestIDFromContext` 取，`WriteProblem` 用它填 `request_id`；用 `mlog.WithAttrs` 加上日志字段 `request_id`。

### AccessLog

`AccessLog(l)` 在每个请求处理完后用 `l` 记录一条 Info 日志，消息是 `http request`，字段有 `method`、`path`、`status`、`bytes`、`duration`。处理器什么都没写时 `status` 是 200。`l` 为 nil 时用 `slog.Default()`。

### Recoverer

`Recoverer(l)` 捕获处理器的 panic：

- 用 `l` 记录一条 Error 日志，消息是 `http handler panic`，`panic` 字段（`mlog.Recovered`）里有 panic 值、类型和调用栈；
- 还没写响应时写 500 Problem；已经开始写响应时不再写任何东西，客户端收到的是不完整的响应；
- `http.ErrAbortHandler`（包括包装过的）是标准库中止请求的约定，不记录，继续往上抛。

`l` 为 nil 时用 `slog.Default()`。

`AccessLog` 和 `Recoverer` 包装了 `http.ResponseWriter`，包装后仍然支持 `http.Flusher`、`http.Hijacker` 和 `http.ResponseController`，SSE、WebSocket 不受影响。

### Timeout

`Timeout(d)` 只给请求的 ctx 设置截止时间，不中断处理器，也不写响应。处理器调用数据库、Redis 等时要传 `r.Context()`，到时间后这些调用返回 `context.DeadlineExceeded`，处理器把错误返回即可。

## 健康检查

```go
mux.Handle("GET /healthz", httpx.Health(nil)) // 存活：进程活着就返回 200
mux.Handle("GET /readyz", httpx.Health(map[string]httpx.Check{ // 就绪：依赖的服务都可用才返回 200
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
auth := httpx.BearerAuthenticator(func(ctx context.Context, token string) (*httpx.Account, error) {
	s, err := sessions.Get(ctx, token)
	if errors.Is(err, ErrSessionNotFound) {
		return nil, httpx.ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	return &httpx.Account{ID: s.UserID, TenantID: s.TenantID}, nil
})
r.Use(httpx.Authenticate(auth))
r.With(httpx.RequireAuth).Get("/me", meHandler)
```

- 没有 `Authorization` 头或不是 Bearer 方式（不区分大小写）时返回 `nil, nil`，可以和其他方式组合；`Bearer` 后面是空的时返回 `ErrUnauthenticated`。
- `verify` 在令牌无效时应返回 `ErrUnauthenticated`；返回 nil 身份也按令牌无效处理。
- `verify` 为 nil 时 `BearerAuthenticator` panic。

### 和 tenant 一起用

身份里的 `TenantID` 可以交给 `tenant.Credential` 识别租户。租户中间件依赖鉴权结果，要放在 `Authenticate` 之后：

```go
resolvers := []tenant.Resolver{
	tenant.Credential(func(r *http.Request) (string, bool) {
		p, ok := httpx.AccountFromContext(r.Context())
		if !ok || p.TenantID == "" {
			return "", false
		}
		return p.TenantID, true
	}),
	tenant.Header("X-Tenant-ID"),
}
r.Use(httpx.Authenticate(auth))
r.Use(tenant.Middleware(resolvers))
```

## 和 Drupal 的对应关系

| Drupal | httpx |
| --- | --- |
| `throw new NotFoundHttpException()` | `return httpx.NotFound(detail)`，处理器用 `Handle` 包装 |
| `ExceptionJsonSubscriber` 把异常转成 JSON 响应 | `WriteError` 写成 RFC 9457 Problem |
| `ExceptionLoggingSubscriber` 记录异常 | `WriteError` 用 slog 记录 5xx（`mlog.Err`） |
| `JsonResponse` | `WriteJSON` |
| REST 反序列化 + 实体约束校验，失败 422 | `Bind`、`Decode`、`Validate`，失败 422 + 字段错误列表 |
| Constraint 插件 | `Validator().RegisterValidation` |
| `http_middleware` 服务，按 priority 排序 | `func(http.Handler) http.Handler`，按注册顺序 |
| `_drupal_exception_handler` 兜底 | `Recoverer`（`mlog.Recovered`） |
| `hook_requirements('runtime')` | `Health` |
| `AuthenticationProviderInterface` | `Authenticator` |
| `AccountInterface`、`current_user` 服务 | `Account`、`AccountFromContext` |
| 路由要求 `_user_is_logged_in: 'TRUE'` | `RequireAuth` |

Drupal 核心没有请求 ID 和访问日志，这里有 `RequestID`、`AccessLog`。

下面这些不做：

| 不做 | 原因和替代办法 |
| --- | --- |
| 权限和角色授权（`_permission`、`_role`） | 由业务按 `Account.Claims` 或自己的权限模块判断，拒绝时返回 `Forbidden` |
| 用户模块、登录、JWT 解析 | 只定义 `Authenticator` 接口，令牌的签发和校验由业务实现 |
| 响应缓存（Page Cache、Dynamic Page Cache） | 需要时在业务里用 `cache` 包 |
| cookie 登录的 CSRF 校验 | 只考虑 Bearer 令牌；用 cookie 登录时自己加 CSRF 中间件 |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrUnauthenticated` | `Authenticator` 返回它表示凭证无效，`Authenticate` 响应 401 |
| `*Error` | 带状态码的错误；`Bind`、`Decode` 在请求体有问题时返回 400 的 `*Error` |
| `*ValidationError` | `Bind`、`Decode`、`Validate` 校验不通过 |

`ErrUnauthenticated` 用 `errors.Is` 判断，另外两个用 `errors.As`：

```go
var ve *httpx.ValidationError
if errors.As(err, &ve) {
	for _, f := range ve.Fields {
		fmt.Println(f.Field, f.Rule, f.Message)
	}
}
```

调用方的编程错误会 panic：`BearerAuthenticator(nil)`、`Health` 的检查函数是 nil。本包自己的错误文本都以 `httpx:` 开头（原样返回的 `*json.InvalidUnmarshalError`、`*validator.InvalidValidationError` 除外），如 `httpx: status 404: Article not found`、`httpx: validation failed: title (required), tags[0] (min)`。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Handle(h) http.HandlerFunc` | 包装返回 `error` 的处理器，出错时用 `WriteError` 写响应 |
| `HandlerFunc` | `func(w, r) error` |
| `WriteJSON(w, status, v) error` | 编码成 JSON 写出，只在无法编码时返回错误 |
| `WriteError(w, r, err)` | 按规则把错误写成 Problem，5xx 记日志 |
| `WriteProblem(w, r, p)` | 填默认值后写出 `Problem` |
| `Problem`、`FieldError` | 错误响应体和字段错误 |
| `Error`、`NewError(status, code, detail)` | 带状态码的错误 |
| `BadRequest`、`Unauthorized`、`Forbidden`、`NotFound`、`Conflict` | 创建 400、401、403、404、409 的 `*Error` |
| `ValidationError` | 校验失败，`Fields` 是字段错误 |
| `Bind(r, v) error`、`Decode[T](r) (T, error)` | 解码 JSON 请求体并校验 |
| `Validate(ctx, v) error` | 校验结构体 |
| `Validator() *validator.Validate` | 共用的校验器，用来注册自定义规则 |
| `MaxBodyBytes` | 请求体最大字节数，1 MiB |
| `TranslationsFS() fs.FS` | 自带的翻译文件，交给 `mlang.Translator.Load` |
| `RequestID`、`RequestIDFromContext(ctx)` | 请求 ID 中间件，取 ctx 里的请求 ID |
| `AccessLog(l)` | 访问日志中间件 |
| `Recoverer(l)` | panic 恢复中间件 |
| `Timeout(d)` | 设置 ctx 截止时间的中间件 |
| `Health(checks) http.Handler`、`Check` | 健康检查处理器和检查函数 |
| `Authenticator`、`AuthenticatorFunc`、`Account` | 鉴权接口和身份 |
| `Authenticate(a)`、`RequireAuth` | 鉴权中间件 |
| `AccountFromContext(ctx)` | 取 ctx 里的身份 |
| `BearerAuthenticator(verify)` | Bearer 令牌的 `Authenticator` 示例 |
| `ErrUnauthenticated` | 凭证无效 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/httpx
```

## 测试

```bash
go test ./httpx/...
```

`example_test.go` 里的 `ExampleHandle`、`ExampleDecode`、`ExampleWriteError`、`ExampleBearerAuthenticator` 带 `// Output:`，会作为测试运行，输出和文档保持一致。

`TestTranslationsComplete` 检查 `translations/zh-CN.toml` 和代码一致：代码里每条 `mlang.T` 原文都有非空翻译，翻译文件里每条消息要么是代码里的原文，要么是 HTTP 状态文本。改了或新增提示语时，同时改翻译文件。

业务处理器用 `httptest` 测试，不用启动服务；ctx 里没有 `Translator` 时提示语是英文原文，直接断言即可：

```go
h := httpx.Handle(createArticle)
rec := httptest.NewRecorder()
h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/articles", strings.NewReader(`{}`)))

assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
var p httpx.Problem
require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
assert.Equal(t, []httpx.FieldError{{Field: "title", Rule: "required", Message: "title is required"}}, p.Errors)
```
