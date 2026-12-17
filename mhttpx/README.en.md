# mhttpx

[简体中文](README.md) | English

The `mhttpx` package gives HTTP handlers one consistent style: a handler just does `return err`, and errors are written as JSON following [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) (problem details). JSON request bodies are parsed strictly and can be validated with [mvalid](../mvalid/README.en.md) right after decoding. It also provides a few common middleware (request ID, access log, panic recovery, timeout), a health check handler, and the interfaces for authentication middleware plus a Bearer token example.

```go
import "github.com/qq1060656096/drugox/mhttpx"
```

These are the names business code uses most:

| Name | Purpose |
| --- | --- |
| `Handle(h)` | Wraps a handler that returns `error`; writes a Problem response on error |
| `NotFound(detail)`, `Conflict(detail)`, etc. | Errors with a status code |
| `Decode[T](r)`, `Bind(r, &v)` | Decode a JSON request body, then validate it with mvalid |
| `ReadJSON(r, &v)` | Only decode a JSON request body, leaving validation to the application layer |
| `WriteJSON(w, status, v)` | Write a JSON response |

Middleware and handlers use the standard library shapes (`func(http.Handler) http.Handler`, `http.Handler`), so routers such as `http.ServeMux` and chi work directly; this package does not depend on chi.

Projects started with the `app` package need no wiring of their own: `app` has already installed `ErrorLog`, loaded mhttpx's translations first, installed the middleware in the [recommended order](#middleware), written 404 and 405 as Problems too, and registered `/healthz` and `/readyz`. Modules just use `Handle`, `Decode`, the `*Error` helpers, and so on. The [Quick start](#quick-start) below shows how to use mhttpx on its own, without `app`.

This package does not provide a user module, login, or JWT parsing, nor permission and role authorization or response caching.

## Features

- **Handlers return errors directly**: `Handle` wraps `func(w, r) error`, and errors go to `WriteError` to write the response uniformly, so no handler builds error JSON itself.
- **A unified error format**: every error response is `application/problem+json`, with a business error code `code`, field errors `errors`, and `request_id` added to the standard fields.
- **Internal errors do not leak**: any unrecognized error becomes a 500 with no error message in the response, and the internal cause `Err` of an `*Error` goes only to the log. 5xx errors are logged automatically.
- **Strict request body parsing**: unknown fields, multiple JSON values, or a body over 1 MiB all return 400, with a message telling the client exactly what is wrong.
- **Failed validation is always a 422**: `Bind` and `Decode` validate with [mvalid](../mvalid/README.en.md), and `WriteError` writes `*mvalid.Error` as a 422 with a list of field errors; the same holds when validation lives in the application layer (such as a module's service).
- **A request ID ties responses and logs together**: `RequestID` writes the same ID into the response header, the Problem's `request_id`, and every log line of the request.
- **Authentication defines only interfaces**: `Authenticator` identifies the caller, and `Authenticate` and `RequireAuth` let requests through or reject them; how tokens are issued and verified is up to the business.

## Quick start

`config.yaml`:

```yaml
log:
  level: info
  outputs:
    - driver: console
lang:
  default_language: en
  languages: [en, zh-CN]
```

`main.go`:

```go
type CreateArticleInput struct {
	Title string   `json:"title" validate:"required,max=200"`
	Tags  []string `json:"tags" validate:"max=5,dive,min=1"`
}

func createArticle(w http.ResponseWriter, r *http.Request) error {
	in, err := mhttpx.Decode[CreateArticleInput](r) // bind + validate
	if err != nil {
		return err // a bad body returns 400, a validation failure returns 422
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
	// load drugox's built-in translations first: mhttpx's status titles and request body errors, mvalid's validation messages
	for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS()} {
		if err := tr.Load(fsys); err != nil {
			return err
		}
	}

	mux := http.NewServeMux()
	mux.Handle("POST /articles", mhttpx.Handle(createArticle))
	mux.Handle("GET /healthz", mhttpx.Health(nil))
	mux.Handle("GET /readyz", mhttpx.Health(map[string]mhttpx.Check{
		"db": func(ctx context.Context) error { return db.PingContext(ctx) },
	}))

	// wrap from the inside out; a request passes RequestID → language negotiation → AccessLog → Recoverer → ErrorLog → Timeout → mux
	var h http.Handler = mux
	h = mhttpx.Timeout(30 * time.Second)(h)
	h = mhttpx.ErrorLog(logger.Channel("http"))(h) // WriteError logs 5xx with it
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

Access log (console driver, text format):

```text
time=2026-12-10T23:32:55.817+08:00 level=INFO msg="http request" channel=access method=POST path=/articles status=422 bytes=287 duration=176.166µs request_id=DHVPE2MGTLIY4FSG7YGQWDO3JA
```

With chi, just `r.Use(...)` the middleware in the same order; see [Middleware](#middleware). When no route matches, `http.ServeMux` returns plain text rather than a Problem; see [Unmatched routes](#unmatched-routes).

## Handlers

### Handle and WriteJSON

```go
r.Get("/articles/{id}", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
	a, err := svc.Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, ErrNotFound) {
		return mhttpx.NotFound(mlang.T(r.Context(), "Article not found"))
	}
	if err != nil {
		return err // unknown error: returns 500; details go to the log and are not exposed in the response
	}
	return mhttpx.WriteJSON(w, http.StatusOK, a)
}))
```

- `Handle` converts a `HandlerFunc` (`func(w, r) error`) into an `http.HandlerFunc`, and the returned error goes to `WriteError`.
- Do not return an error after the response has started being written, or the error response will be appended to what was already written.
- `WriteJSON` returns an error only when `v` cannot be encoded as JSON. At that point nothing has been written yet, so returning it to `Handle` produces a 500. Errors writing the response body (usually the client disconnecting) are ignored.

### Returning errors

`*Error` is an error with a status code:

```go
type Error struct {
	Status int    // HTTP status code; should be 4xx or 5xx, other values are treated as 500
	Code   string // business error code, written to the Problem's code; may be empty
	Detail string // message for the client, written to the Problem's detail; the caller translates it
	Err    error  // internal cause, logged only and never returned to the client
}
```

Common status codes have shortcut functions `BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, and `Conflict`; use `NewError(status, code, detail)` for others:

```go
e := mhttpx.Conflict(mlang.T(ctx, "Slug already exists"))
e.Code = "article.slug_exists" // clients branch on code, not on the detail text
e.Err = err                    // internal cause, logged only
return e

return mhttpx.NewError(http.StatusTooManyRequests, "rate_limited", mlang.T(ctx, "Too many requests, try again later"))
```

`Detail` is for the client: write the English source text with `mlang.T` and it is translated into the request's language. `*Error` implements `Unwrap`, so `errors.Is(e, ErrX)` can find `Err`.

### WriteError rules

| Error (checked with `errors.As`, so wrapped errors work) | Response |
| --- | --- |
| `*Error` | Its `Status` (500 if outside 400-599), `Code`, and `Detail` |
| `*mvalid.Error` | 422, with `errors` as the field error list |
| Anything else | 500, with no error information in the response |

Logging uses the logger that [`ErrorLog`](#errorlog) put in the request's ctx, or slog's default logger without `ErrorLog`. The message is `http request failed` and the fields are `error` (`mlog.Err`), `method`, and `path`:

- 5xx is logged at Error level;
- A 4xx `*Error` that carries `Err` is logged at Debug level to help troubleshooting; other 4xx are not logged.

```text
time=2026-12-10T23:32:55.817+08:00 level=ERROR msg="http request failed" error.msg="db: connection refused" error.type=*errors.errorString method=GET path=/boom request_id=req-5
```

To write to the outputs from your mlog config and include `request_id`, install `mhttpx.ErrorLog(logger.Channel("http"))`; there is no need to change the process's default logger.

### Unmatched routes

When no route matches, the router responds itself, without going through `Handle`: `http.ServeMux` returns a `text/plain` `404 page not found`, and 405 is plain text too, in a different format from other errors. With chi you can write these as Problems as well:

```go
r := chi.NewRouter()
r.NotFound(func(w http.ResponseWriter, r *http.Request) {
	mhttpx.WriteProblem(w, r, mhttpx.Problem{Status: http.StatusNotFound})
})
r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "GET, PUT") // RFC 9110 requires an Allow header on 405; compute it from the actual routes
	mhttpx.WriteProblem(w, r, mhttpx.Problem{Status: http.StatusMethodNotAllowed})
})
```

- Once you set your own `MethodNotAllowed`, chi no longer writes the `Allow` header, so compute it yourself: `methodNotAllowed` in `app/router.go` checks each method against the current path with `Mux.Match`.
- Set these two before mounting sub-routers, and the sub-routers inherit them.
- With the `app` package they are already set.

## Error format

The response header is `Content-Type: application/problem+json`. `type`, `title`, `status`, `detail`, and `instance` are the standard RFC 9457 fields; `code`, `errors`, and `request_id` are extensions:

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

| Field | Description | When empty |
| --- | --- | --- |
| `type` | URI identifying the error type | `about:blank` |
| `title` | Short description of the error type | The translated HTTP status text, such as `Not Found` or `未找到` |
| `status` | HTTP status code | 500 |
| `detail` | Specific description of this error | Omitted |
| `instance` | The request that failed | The request path |
| `code` | Business error code | Omitted |
| `errors` | Field validation errors (`mvalid.FieldError`): `field`, `rule`, `message` | Omitted |
| `request_id` | Request ID | Taken from ctx (see [RequestID](#requestid)); omitted if absent |

- To customize `type` or `title`, build a `Problem` and call `WriteProblem(w, r, p)`; unset fields are filled in as in the table above.
- A 401 response must carry a `WWW-Authenticate` header (RFC 9110); if the response headers do not have one yet, `WriteProblem` sets it to `Bearer`.
- For `title` translation see [Translations](#translations): mhttpx ships Chinese titles for the common status codes, and other status codes output English.

## Request body parsing and validation

### ReadJSON, Bind, and Decode

`ReadJSON` only decodes; `Bind` and `Decode` decode and then validate with [mvalid](../mvalid/README.en.md). `Decode` returns a new value, and `Bind` decodes into an existing one:

```go
in, err := mhttpx.Decode[CreateArticleInput](r) // decode + validate
```

```go
var in CreateArticleInput
err := mhttpx.Bind(r, &in) // same as above
```

```go
var in service.CreateInput
err := mhttpx.ReadJSON(r, &in) // only decode; the service validates
```

- The body is decoded as JSON, unknown fields are not allowed, the maximum size is `MaxBodyBytes` (1 MiB), and there can be only one JSON value (only whitespace may follow).
- When `Bind` and `Decode` decode into a struct (`v` is a pointer to a struct), the result is validated with `mvalid.Validate`; maps, slices, and so on are decoded without validation.
- When input is shared by several entry points (HTTP, command line, queue, and so on), put the validation in the application layer (such as a module's service) and use `ReadJSON` in the HTTP handler, so nothing is validated twice.
- A `v` that is not a non-nil pointer is a caller error and returns `*json.InvalidUnmarshalError` as is, which `WriteError` treats as a 500.

If there is a problem with the body, it returns a 400 `*Error` whose `Detail` is already translated with `mlang.T` and whose original error is in `Err`:

| Request body | detail |
| --- | --- |
| Empty, whitespace only, or `r.Body` is nil | `Request body is empty` |
| Not valid JSON, truncated, or followed by extra data | `Request body is not valid JSON` |
| Has a field the struct does not have | `Request body contains unknown field author`; a nested field is written with its full path, such as `author.nick` or `items[1].qty` |
| A field has the wrong type, such as `{"age":"ten"}` | `Field age has an invalid type`; array elements are written as in validation errors: `tags[0]`, `items[1].sku` |
| Exceeds `MaxBodyBytes` | `Request body must not exceed 1048576 bytes` |
| Anything else, such as a wrong top-level type (an array for a struct) or a body read error | `Request body is invalid` |

### Validation

For validation rules, field names, custom rules, and messages, see [mvalid](../mvalid/README.en.md). On failed validation, `Bind`, `Decode`, and `mvalid.Validate` all return `*mvalid.Error`; the handler just returns it, and `WriteError` writes it as a 422.

For data that is not in the request body, such as query and path parameters, fill it into a struct yourself and validate with `mvalid.Validate`:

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

## Translations

A Problem's `title`, the request body errors' `detail`, and authentication errors are all translated with `mlang.T` (validation messages are translated by mvalid; see [mvalid](../mvalid/README.en.md#translations)). The language comes from ctx, so requests must pass through `Translator.Middleware` first. When ctx has no `Translator`, the English source text is output.

mhttpx ships Chinese translations (`zh-CN.toml`), available through `TranslationsFS()`. When loading in the order "framework → module → project", load it first; module and project translation files can override the same source text:

```go
for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS(), articleFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

For example, to phrase something differently in a project, write the same source text in the project's `translations/zh-CN.toml`:

```toml
["Request body is empty"]
other = "请提交请求体"
```

The built-in translations include:

- Titles for common HTTP statuses: 400, 401, 403, 404, 405, 408, 409, 413, 415, 422, 429, 500, 501, 502, 503, 504;
- Messages for request body errors and authentication errors.

Other languages are translated by the project itself; see `translations/zh-CN.toml` for the source text. The source text of status titles is the return value of `http.StatusText`, not a string literal, so `mlang/extract` cannot extract it and you must write it into the translation file by hand.

## Middleware

The recommended order:

```go
r.Use(mhttpx.RequestID) // request ID: response header, ctx, log field
r.Use(tr.Middleware)    // language negotiation: error responses written afterward get the right language
r.Use(mhttpx.AccessLog(logger.Channel("access")))
r.Use(mhttpx.Recoverer(logger.Channel("http")))
r.Use(mhttpx.ErrorLog(logger.Channel("http"))) // the logger WriteError logs errors with
r.Use(mhttpx.Timeout(30 * time.Second))
```

- `AccessLog` and `Recoverer` must come after `RequestID` for the logs to carry `request_id`, and they must use a logger created by the mlog package, which is what reads the fields in ctx.
- `AccessLog` goes before `Recoverer` so it can record the 500 returned after a panic.
- Put authentication and tenant middleware after these; see [Authentication](#authentication).

### RequestID

- A valid `X-Request-ID` request header is kept: 1 to 128 characters, containing only `A-Z`, `a-z`, `0-9`, `-`, `_`, and `.`. A request ID generated by an upstream gateway can therefore tie the gateway's and the service's logs together.
- Otherwise a random 26-character ID is generated with `crypto/rand.Text`, such as `KX4Z3B7Q2YH6NV5TJ2PMWRCD7A`.
- It is written back in the `X-Request-ID` response header and put into ctx, where `RequestIDFromContext` retrieves it and `WriteProblem` uses it to fill `request_id`; the log field `request_id` is added with `mlog.WithAttrs`.

### AccessLog

After each request is handled, `AccessLog(l)` writes one Info log with `l`: the message is `http request` and the fields are `method`, `path`, `status`, `bytes`, and `duration`. If the handler wrote nothing, `status` is 200. When `l` is nil, `slog.Default()` is used.

### Recoverer

`Recoverer(l)` catches handler panics:

- It writes an Error log with `l`, with the message `http handler panic`; the `panic` field (`mlog.Recovered`) holds the panic value, type, and call stack;
- If no response has been written yet, it writes a 500 Problem; if the response has already started, it writes nothing more, and the client receives an incomplete response;
- `http.ErrAbortHandler` (including wrapped) is the standard library's convention for aborting a request; it is not logged and is re-panicked upward.

When `l` is nil, `slog.Default()` is used.

`AccessLog` and `Recoverer` wrap `http.ResponseWriter`, and the wrapper still supports `http.Flusher`, `http.Hijacker`, and `http.ResponseController`, so SSE and WebSocket are unaffected.

### ErrorLog

`ErrorLog(l)` puts `l` in the request's ctx, and `WriteError` (also when `Handle` gets an error) then logs errors with it, see [WriteError rules](#writeerror-rules). Without it, or when `l` is nil, `WriteError` uses `slog.Default()`. When a process runs several services, each with its own logger, none of them needs to change the process's default logger for it.

### Timeout

`Timeout(d)` only sets a deadline on the request's ctx. It does not interrupt the handler or write a response. Handlers must pass `r.Context()` when calling the database, Redis, and so on; once the time is up those calls return `context.DeadlineExceeded`, and the handler just returns the error.

## Health checks

```go
mux.Handle("GET /healthz", mhttpx.Health(nil)) // liveness: returns 200 as long as the process is alive
mux.Handle("GET /readyz", mhttpx.Health(map[string]mhttpx.Check{ // readiness: returns 200 only when all dependencies are available
	"db":    func(ctx context.Context) error { return db.PingContext(ctx) },
	"redis": func(ctx context.Context) error { return rdb.Ping(ctx).Err() },
}))
```

- Checks run concurrently, each for at most 2 seconds; a timeout, a returned error, or a panic counts as a failure. A check function that ignores ctx also returns after 2 seconds.
- If all pass it returns 200, otherwise 503, with `Content-Type: application/json`:

```json
{"status":"ok","checks":{"db":"ok","redis":"ok"}}
```

```json
{"status":"fail","checks":{"db":"ok","redis":"dial tcp 127.0.0.1:6379: connect: connection refused"}}
```

- When `checks` is empty (including nil) it always returns 200 `{"status":"ok","checks":{}}`, for use as a liveness check; the `app` package's `/healthz` works this way, and `/readyz` checks the database and Redis.
- A failed item's value is the error text, which may contain internal addresses, so do not expose health check paths to the public internet.
- `checks` is copied when created, so later changes to the original map have no effect; `Health` panics if any check function is nil.

## Authentication

This package only defines interfaces; it does not care how tokens are issued or verified:

| Name | Description |
| --- | --- |
| `Authenticator` | Identifies the caller from a request; `AuthenticatorFunc` lets a plain function implement it |
| `Account` | The identified caller: `ID`, `TenantID`, `Claims`. It means only "who this request is", not a business user entity |
| `Authenticate(a)` | Middleware: identifies the caller with `a` and puts it into ctx; requests without credentials pass through |
| `RequireAuth` | Middleware: responds 401 when ctx has no identity; place it after `Authenticate` |
| `AccountFromContext(ctx)` | Gets the identity in a handler |
| `BearerAuthenticator(verify)` | Example: takes the token from `Authorization: Bearer <token>` and hands it to `verify` |

### The Authenticator contract

`Authenticate(r) (*Account, error)` returns according to the situation, and the `Authenticate` middleware acts accordingly:

| `Authenticator` returns | Middleware behavior |
| --- | --- |
| `nil, nil`: no credentials | Pass through; ctx has no identity |
| `*Account, nil` | Put the identity into ctx and pass through |
| `ErrUnauthenticated` (may be wrapped): wrong, expired, or revoked credentials | 401, with detail `Invalid credentials` and `WWW-Authenticate: Bearer error="invalid_token"` (RFC 6750) |
| `*Error` | Respond with its status code |
| Any other error, such as the authentication service being unavailable | 500, logged |

When `RequireAuth` rejects, it is also a 401, with detail `Authentication required` and `WWW-Authenticate: Bearer`.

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

- With no `Authorization` header, or one that is not Bearer (case-insensitive), it returns `nil, nil`, so it can be combined with other schemes; an empty value after `Bearer` returns `ErrUnauthenticated`.
- `verify` should return `ErrUnauthenticated` for an invalid token; returning a nil identity is also treated as an invalid token.
- `BearerAuthenticator` panics when `verify` is nil.

### Using it with tenant

The `TenantID` in the identity is the user's tenant. Clients can put any tenant in a request header or subdomain, so it only chooses a tenant: a middleware after authentication must make sure the user belongs to it, then replace it with the identity's tenant using `mtenant.WithID`. Place this middleware after `Authenticate`:

```go
// tenantFromAccount uses the tenant of the signed-in identity; when the request also names a tenant, both must agree.
func tenantFromAccount(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		p, ok := mhttpx.AccountFromContext(ctx)
		if !ok || p.TenantID == "" {
			next.ServeHTTP(w, r)
			return
		}
		if id, err := mtenant.ID(ctx); err == nil && id != p.TenantID {
			mhttpx.WriteError(w, r, mhttpx.Forbidden("tenant mismatch")) // the request names a tenant the user does not belong to
			return
		}
		next.ServeHTTP(w, r.WithContext(mtenant.WithID(ctx, p.TenantID)))
	})
}

r.Use(mtenant.Middleware([]mtenant.Resolver{mtenant.Header(mtenant.Key)}))
r.Use(mhttpx.Authenticate(auth))
r.Use(tenantFromAccount)
```

## Not provided

| Not implemented | Reason and alternative |
| --- | --- |
| Permission and role authorization | The business decides from `Account.Claims` or its own permission module, and returns `Forbidden` to reject |
| User module, login, JWT parsing | Only the `Authenticator` interface is defined; the business implements token issuing and verification |
| Response caching | Use the `mcache` package in business code when needed |
| CSRF validation for cookie login | Only Bearer tokens are considered; add your own CSRF middleware if you log in with cookies |

## Error handling

| Error | When |
| --- | --- |
| `ErrUnauthenticated` | Returned by an `Authenticator` to mean invalid credentials; `Authenticate` responds 401 |
| `*Error` | An error with a status code; `Bind` and `Decode` return a 400 `*Error` when the body has a problem |
| `*mvalid.Error` | `Bind` or `Decode` failed validation; see [mvalid](../mvalid/README.en.md) |

Check `ErrUnauthenticated` with `errors.Is`, and the other two with `errors.As`:

```go
var ve *mvalid.Error
if errors.As(err, &ve) {
	for _, f := range ve.Fields {
		fmt.Println(f.Field, f.Rule, f.Message)
	}
}
```

Caller programming errors panic: `BearerAuthenticator(nil)` and a nil check function in `Health`. This package's own error text all starts with `mhttpx:` (except the `*json.InvalidUnmarshalError` returned as is and mvalid's errors), such as `mhttpx: status 404: Article not found`.

## API overview

| Name | Description |
| --- | --- |
| `Handle(h) http.HandlerFunc` | Wraps a handler that returns `error`; on error writes the response with `WriteError` |
| `HandlerFunc` | `func(w, r) error` |
| `WriteJSON(w, status, v) error` | Encodes and writes JSON; returns an error only when encoding fails |
| `WriteError(w, r, err)` | Writes an error as a Problem by the rules; logs 5xx |
| `WriteProblem(w, r, p)` | Fills in defaults and writes a `Problem` |
| `Problem` | The error response body; `Errors` is `[]mvalid.FieldError` |
| `Error`, `NewError(status, code, detail)` | An error with a status code |
| `BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, `Conflict` | Create a 400, 401, 403, 404, or 409 `*Error` |
| `Bind(r, v) error`, `Decode[T](r) (T, error)` | Decode a JSON request body, then validate it with mvalid |
| `ReadJSON(r, v) error` | Only decode a JSON request body, without validation |
| `MaxBodyBytes` | Maximum request body size in bytes, 1 MiB |
| `TranslationsFS() fs.FS` | The built-in translation files; pass to `mlang.Translator.Load` |
| `RequestID`, `RequestIDFromContext(ctx)` | The request ID middleware, and getting the request ID from ctx |
| `AccessLog(l)` | Access log middleware |
| `Recoverer(l)` | Panic recovery middleware |
| `ErrorLog(l)` | Middleware that puts the logger `WriteError` logs with in ctx |
| `Timeout(d)` | Middleware that sets a ctx deadline |
| `Health(checks) http.Handler`, `Check` | The health check handler and check function |
| `Authenticator`, `AuthenticatorFunc`, `Account` | Authentication interfaces and identity |
| `Authenticate(a)`, `RequireAuth` | Authentication middleware |
| `AccountFromContext(ctx)` | Gets the identity from ctx |
| `BearerAuthenticator(verify)` | An example `Authenticator` for Bearer tokens |
| `ErrUnauthenticated` | Invalid credentials |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mhttpx
```

## Testing

```bash
go test ./mhttpx/...
```

`ExampleHandle`, `ExampleDecode`, `ExampleWriteError`, and `ExampleBearerAuthenticator` in `example_test.go` have `// Output:` and run as tests, keeping the output consistent with the documentation.

`TestTranslationsComplete` checks that `translations/zh-CN.toml` matches the code: every `mlang.T` source text in the code has a non-empty translation, and every message in the translation file is either a source text from the code or an HTTP status text. When you change or add a message, update the translation file too.

Test business handlers with `httptest`, with no server needed. When ctx has no `Translator`, messages are the English source text, so you can assert on it directly:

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
