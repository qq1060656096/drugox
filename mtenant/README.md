# mtenant

简体中文 | [English](README.en.md)

`mtenant` 包从 HTTP 请求里识别租户 ID：按顺序尝试几种识别方式（登录凭证、自定义域名、子域名、URL、请求头），把第一个识别出的租户 ID 放进请求的 ctx。它只负责取出 ID，不查数据库，不做租户到库的映射，也不判断当前用户能不能访问这个租户。

```go
import "github.com/qq1060656096/drugox/mtenant"
```

| 名称 | 用途 |
| --- | --- |
| `Middleware(resolvers, opts...)` | 识别租户的 HTTP 中间件，标准库形态 `func(http.Handler) http.Handler` |
| `Header`、`Subdomain`、`Query`、`PathSegment`、`Host`、`Credential` | 各种识别方式 |
| `IDFromContext(ctx)` | 取出识别出的租户 ID |
| `Config`、`FromConfig` | 从配置的 `tenant` 段构造识别方式 |
| `Key` | 租户 ID 在各处统一的名字 `x-tenant-id` |

用 `app` 包启动的项目不用自己挂中间件：配了 `tenant` 段时，模块的路由先经过它，见 [app](../app/README.md#租户)。按租户选库见 [mdb](../mdb/README.md#多租户)。

## 特点

- **按顺序尝试**：识别方式排成一串，第一个识别出的生效，后面的不再尝试；某种方式不适用于当前请求时交给下一个。
- **一个名字到处用**：请求头和查询参数默认叫 `x-tenant-id`（`Key`），`app` 加进日志的字段、`mqueue` 随消息发送的 header 也叫这个名字，排查时按一个名字就能串起来。
- **ID 先校验**：识别出的 ID 必须是 1~64 个字母、数字、`_` 或 `-`，不合法的不进 ctx。
- **能从配置构造**：请求头、子域名、查询参数、路径四种写在配置里就行；登录凭证和自定义域名要业务提供函数，在代码里和配置构造的拼在一起。

## 快速开始

从请求头识别租户，识别不出时返回 400：

```go
mw := mtenant.Middleware([]mtenant.Resolver{mtenant.Header(mtenant.Key)}, mtenant.Required(true))
r.Use(mw) // chi 等路由直接用

func listOrders(w http.ResponseWriter, r *http.Request) {
	id, _ := mtenant.IDFromContext(r.Context()) // 识别出的租户 ID，如 acme
	// 租户 ID 对应哪个库、当前用户能不能访问，由业务决定
}
```

| 请求 | 结果 |
| --- | --- |
| `X-Tenant-ID: acme` | 200，`IDFromContext` 返回 `acme`；请求头不区分大小写 |
| 没有这个请求头 | 400 `mtenant: not found` |
| `X-Tenant-ID: bad id!` | 400 `mtenant: invalid id` |

## 识别方式

| 识别方式 | 从哪里取 | 例子 |
| --- | --- | --- |
| `Header(name)` | 请求头，为空时识别不出 | `X-Tenant-ID: acme` → `acme` |
| `Subdomain(base)` | 紧挨着 `base` 的那一级子域名，忽略端口、转成小写 | `base` 为 `example.com` 时，`acme.example.com` 和 `www.acme.example.com` 都是 `acme` |
| `Query(name)` | 查询参数，为空时识别不出 | `?x-tenant-id=acme` → `acme` |
| `PathSegment(index)` | 路径的第 `index` 段，从 1 开始 | `index` 为 1 时 `/acme/orders` → `acme` |
| `Host(lookup)` | 自定义域名：业务按主机名查表，主机名已去掉端口和末尾的点、转成小写 | `shop.acme.com` → `acme` |
| `Credential(fn)` | 登录凭证：业务从鉴权中间件放进 ctx 的身份里取 | 用户所属的租户 |

请求头、查询参数、路径和子域名都是客户端可以随意填写的，只能用来**选**租户，不能当作访问授权。要限制用户只能访问自己的租户，用 `Credential`，或者在业务里检查。

自定义识别方式实现 `Resolver` 接口，或者用 `ResolverFunc` 包装一个函数：识别出来时返回 `ok` 为 true；不适用于当前请求时返回 false，交给下一个；返回错误时停止识别。返回的 ID 由中间件校验。

## 配置

```yaml
tenant:
  resolvers: [header, subdomain]   # 按顺序尝试；可选 header、subdomain、query、path
  required: false                  # true 时识别不出租户返回错误
  header: x-tenant-id              # header 用，默认 x-tenant-id
  base_domain: example.com         # subdomain 用，必填：acme.example.com → acme
  query_param: x-tenant-id         # query 用，默认 x-tenant-id：?x-tenant-id=acme
  path_segment: 1                  # path 用，必填：/acme/orders 的第 1 段 → acme
```

```go
var cfg mtenant.Config
if err := src.Decode("tenant", &cfg); err != nil {
	return err
}
resolvers, err := mtenant.FromConfig(cfg) // 先校验，所有错误一次返回
if err != nil {
	return err
}
r.Use(mtenant.Middleware(resolvers, mtenant.Required(cfg.Required)))
```

`Validate`（`FromConfig` 会调用）检查识别方式的名字、用了 `subdomain` 时的 `base_domain`、用了 `path` 时的 `path_segment`，所有错误用 `errors.Join` 一次返回。

## 在代码里组合

登录凭证和自定义域名只能在代码里构造。下面的例子凭证优先，其次子域名，最后请求头；`Credential` 依赖鉴权结果，所以租户中间件放在鉴权中间件之后：

```go
resolvers := []mtenant.Resolver{
	mtenant.Credential(func(r *http.Request) (string, bool) {
		u, ok := auth.UserFromContext(r.Context())
		if !ok {
			return "", false
		}
		return u.TenantID, true
	}),
	mtenant.Subdomain("example.com"),
	mtenant.Header(mtenant.Key),
}
r.Use(authMiddleware)
r.Use(mtenant.Middleware(resolvers,
	mtenant.Required(true),
	mtenant.OnResolved(func(ctx context.Context, id string) context.Context {
		return log.WithAttrs(ctx, slog.String(mtenant.Key, id)) // 把租户 ID 加进这次请求的日志
	}),
))
```

不经过 HTTP 时（命令行、消息消费者、测试）用 `WithID` 把租户 ID 放进 ctx。

## 不做的事

| 事情 | 由谁负责 |
| --- | --- |
| 租户 ID 对应哪个库 | `mdb` 按租户选库；用 `app` 生成的项目由 `internal/infra/bizdb` 选 |
| 当前用户能不能访问这个租户 | 业务：用 `Credential` 从登录凭证取，或者识别后自己检查 |
| 租户存不存在 | 业务查表；按租户选库时这个租户没有库，`mdb` 返回 `ErrDatabaseNotFound`（生成的项目里是 `bizdb.ErrUnknownTenant`） |
| 缓存租户信息 | 业务 |

## 错误处理

识别出错时中间件调用 `OnError` 设置的函数，不再往下处理请求。默认用 `http.Error` 写 400 和错误文本；`Resolver` 返回的错误文本也会写给客户端，不想暴露时用 `OnError` 自定义（`app` 就自定义成了 problem details，原因只写日志）。

| 错误 | 场景 |
| --- | --- |
| `ErrNotFound` | `Required(true)` 时所有识别方式都没有识别出租户 |
| `ErrInvalidID` | 识别出的 ID 没有通过 `ValidID` |
| `Resolver` 返回的错误 | 原样交给 `OnError` |
| `tenant.base_domain: mtenant: required by the subdomain resolver` 等，以配置路径开头 | `Config.Validate`、`FromConfig`：配置写错 |

`Middleware` 的 `resolvers` 里有 nil、`Host` 或 `Credential` 传入 nil 函数时 panic：这是代码写错，启动时就会发现。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Middleware(resolvers, opts...) func(http.Handler) http.Handler` | 识别租户 ID 的中间件 |
| `Required(bool)`、`OnError(fn)`、`OnResolved(fn)` | 中间件的选项：识别不出时是否报错、出错时怎么写响应、识别出后改 ctx |
| `Resolver`、`ResolverFunc` | 识别方式的接口和函数适配 |
| `Header`、`Subdomain`、`Query`、`PathSegment`、`Host`、`Credential` | 内置的识别方式 |
| `Config`、`(Config) Validate()`、`FromConfig(Config)` | 从配置构造识别方式 |
| `WithID(ctx, id)`、`IDFromContext(ctx)` | 放进、取出 ctx 里的租户 ID |
| `ValidID(id)` | 租户 ID 是否合法：1~64 个字母、数字、`_`、`-` |
| `Key` | `x-tenant-id` |
| `ErrNotFound`、`ErrInvalidID` | 识别不出、ID 不合法 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mtenant
```

## 测试

```bash
go test ./mtenant/...
```

`example_test.go` 里的例子带 `// Output:`，会作为测试运行。测试自己的 handler 时用 `httptest` 设好请求头，或者直接用 `WithID` 把租户 ID 放进请求的 ctx。
