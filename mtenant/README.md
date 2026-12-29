# mtenant

`mtenant` 包从 HTTP 请求里识别租户 ID：按顺序尝试几种识别方式（请求头、子域名、查询参数、路径），把第一个识别出的租户 ID 放进请求的 ctx，业务用 `ID`、`IDInt64` 取出。它只负责取出 ID、检查格式、往下传，不查数据库，不做租户到库的映射，也不判断当前用户能不能访问这个租户：ID 是什么意思、能不能访问，都由业务决定。

```go
import "github.com/qq1060656096/drugox/mtenant"
```

| 名称 | 用途 |
| --- | --- |
| `Middleware(resolvers, opts...)` | 识别租户的 HTTP 中间件，标准库形态 `func(http.Handler) http.Handler` |
| `Header`、`Subdomain`、`Query`、`PathSegment` | 各种识别方式 |
| `ID(ctx)`、`IDInt64(ctx)` | 取出租户 ID：字符串，或者规范写法的正整数 |
| `WithID(ctx, id)` | 放进租户 ID：命令行、任务、测试，以及业务自己确定的租户（如登录凭证里的） |
| `Config`、`FromConfig` | 从配置的 `tenant` 段构造识别方式 |
| `Key` | 租户 ID 在各处统一的名字 `x-tenant-id` |

用 `app` 包启动的项目不用自己挂中间件：配了 `tenant` 段时，模块的路由先经过它，见 [app](../app/README.md#租户)。按租户选库见 [mdb](../mdb/README.md#多租户)。

## 特点

- **按顺序尝试**：识别方式排成一串，第一个识别出的生效，后面的不再尝试；某种方式不适用于当前请求时交给下一个。
- **一个名字到处用**：请求头和查询参数默认叫 `x-tenant-id`（`Key`），`app` 加进日志的字段、`mqueue` 随消息发送的 header 也叫这个名字，排查时按一个名字就能串起来。
- **ID 先校验**：识别出的 ID 必须是 1~64 个字符，第一个是字母或数字，其余是字母、数字或 `_` `.` `@` `+` `-`，不合法的不进 ctx。这只是传输层面的检查，挡住会破坏日志、缓存 key、URL 的字符；ID 还要满足什么由业务决定。
- **整数 ID 一种写法**：`IDInt64` 只认 `1`、`1024` 这样的正整数，`007`、`+7` 都不算，所以缓存 key、日志里的 ID 和整数一一对应。
- **能从配置构造**：四种识别方式写在配置里就行。登录凭证、自定义域名这类要业务逻辑才能得到的租户，由业务自己的中间件用 `WithID` 放进 ctx。

## 快速开始

从请求头识别租户，识别不出时返回 400：

```go
mw := mtenant.Middleware([]mtenant.Resolver{mtenant.Header(mtenant.Key)}, mtenant.Required(true))
r.Use(mw) // chi 等路由直接用

func listOrders(w http.ResponseWriter, r *http.Request) {
	id, err := mtenant.ID(r.Context()) // 识别出的租户 ID，如 acme
	// 租户 ID 对应哪个库、当前用户能不能访问，由业务决定
}
```

| 请求 | 结果 |
| --- | --- |
| `X-Tenant-ID: acme` | 200，`ID` 返回 `acme`；请求头名不区分大小写 |
| 没有这个请求头 | 400 `mtenant: not found` |
| `X-Tenant-ID: bad id!` | 400 `mtenant: invalid id` |

## 识别方式

| 识别方式 | 从哪里取 | 例子 |
| --- | --- | --- |
| `Header(name)` | 请求头，为空时识别不出 | `X-Tenant-ID: acme` → `acme` |
| `Subdomain(base)` | 紧挨着 `base` 的那一级子域名，忽略端口、转成小写 | `base` 为 `example.com` 时，`acme.example.com` 和 `www.acme.example.com` 都是 `acme` |
| `Query(name)` | 查询参数，为空时识别不出 | `?x-tenant-id=acme` → `acme` |
| `PathSegment(index)` | 路径的第 `index` 段，从 1 开始 | `index` 为 1 时 `/acme/orders` → `acme` |

请求头、查询参数、路径和子域名都是客户端可以随意填写的，只能用来**选**租户，不能当作访问授权：业务的鉴权中间件要确认当前用户属于这个租户，见下面的[业务自己确定的租户](#业务自己确定的租户)。

按顺序尝试时，前面的识别不出就用后面的。面向公网时用 `subdomain` 或 `path` 一种，租户写在 URL 里；网关之后、服务之间用 `header`。不要把 `header` 排在后面兜底：子域名识别不出时，客户端又能用请求头随意指定租户。查询参数里的 `+` 会被解码成空格，ID 里有 `+` 时客户端要写成 `%2B`。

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

`Validate`（`FromConfig` 会调用）检查识别方式的名字、用了 `subdomain` 时的 `base_domain`（必须是纯域名，不带协议、端口、路径和通配符，中文域名写成 `xn--` 开头的形式）、用了 `path` 时的 `path_segment`，所有错误用 `errors.Join` 一次返回。

## 取出租户 ID

| 函数 | 返回 | 出错 |
| --- | --- | --- |
| `ID(ctx)` | 租户 ID 字符串 | 没有租户返回 `ErrNotFound`；不合法返回 `ErrInvalidID` |
| `IDInt64(ctx)` | 租户 ID 对应的 `int64` | 同 `ID`；不是规范写法的正整数（`0`、`007`、`+7`、`acme`）返回 `ErrInvalidID` |
| `MustID(ctx)`、`MustIDInt64(ctx)` | 同上 | 出错时 panic |

`Must` 版只用在一定有租户的地方，如任务里自己用 `WithID` 放进租户之后的代码。处理请求和消息时用 `ID`、`IDInt64`：客户端没带租户是请求的错误，应该返回 400，panic 会变成 500。

## 业务自己确定的租户

登录凭证里用户所属的租户、按自定义域名查表得到的租户，要业务逻辑才能得到，本包不提供这类识别方式：业务自己的中间件确定租户后用 `WithID` 放进 ctx。鉴权中间件放在租户中间件之后，请求里也带了租户时先检查两者一致：

```go
func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := auth.Verify(r) // 业务自己的鉴权
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := r.Context()
		if id, err := mtenant.ID(ctx); err == nil && id != u.TenantID {
			http.Error(w, "forbidden", http.StatusForbidden) // 请求的租户不是用户所属的租户
			return
		}
		next.ServeHTTP(w, r.WithContext(mtenant.WithID(ctx, u.TenantID)))
	})
}
```

不经过 HTTP 时（命令行、消息消费者、任务、测试）也用 `WithID` 把租户 ID 放进 ctx。

## 不做的事

| 事情 | 由谁负责 |
| --- | --- |
| 租户 ID 对应哪个库 | `mdb` 切库；`drugox new --profile tenant-db`、`--profile saas` 生成的项目由 `internal/infra/idb` 选：前者按租户 ID 找库 `tenant_<id>`，后者查租户表里记的库名 |
| 租户 ID 是什么意思，如只能是数字、只能小写 | 业务：取出后按自己的规则检查；`--profile tenant-db`、`--profile saas` 生成的项目在 `internal/infra/idb` 的 `TenantID` 里，后者只认正整数 |
| 当前用户能不能访问这个租户 | 业务的鉴权中间件，见[业务自己确定的租户](#业务自己确定的租户) |
| 从登录凭证、自定义域名得到租户 | 业务的中间件，用 `WithID` 放进 ctx；从登录后的 token 得到的例子是 `--profile saas` 生成的项目的 `oauth.RequireLogin` |
| 租户存不存在 | 业务查表；按租户选库时这个租户没有库，`mdb` 返回 `ErrDatabaseNotFound`（`--profile tenant-db`、`--profile saas` 生成的项目里是 `idb.ErrUnknownTenant`） |
| 缓存租户信息 | 业务 |

## 错误处理

识别出错时中间件调用 `OnError` 设置的函数，不再往下处理请求。默认用 `http.Error` 写 400 和错误文本；`Resolver` 返回的错误文本也会写给客户端，不想暴露时用 `OnError` 自定义（`app` 就自定义成了 problem details，原因只写日志）。

| 错误 | 场景 |
| --- | --- |
| `ErrNotFound` | `Required(true)` 时所有识别方式都没有识别出租户；`ID`、`IDInt64` 取的 ctx 里没有租户 |
| `ErrInvalidID` | 识别出的 ID 没有通过 `ValidID`；`IDInt64` 取的 ID 不是规范写法的正整数 |
| `Resolver` 返回的错误 | 原样交给 `OnError` |
| `tenant.base_domain: mtenant: required by the subdomain resolver` 等，以配置路径开头 | `Config.Validate`、`FromConfig`：配置写错 |

`Middleware` 的 `resolvers` 里有 nil 时 panic：这是代码写错，启动时就会发现。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Middleware(resolvers, opts...) func(http.Handler) http.Handler` | 识别租户 ID 的中间件 |
| `Required(bool)`、`OnError(fn)`、`OnResolved(fn)` | 中间件的选项：识别不出时是否报错、出错时怎么写响应、识别出后改 ctx |
| `Resolver`、`ResolverFunc` | 识别方式的接口和函数适配 |
| `Header`、`Subdomain`、`Query`、`PathSegment` | 内置的识别方式 |
| `Config`、`(Config) Validate()`、`FromConfig(Config)` | 从配置构造识别方式 |
| `WithID(ctx, id)` | 把租户 ID 放进 ctx |
| `ID(ctx)`、`IDInt64(ctx)`、`MustID(ctx)`、`MustIDInt64(ctx)` | 取出 ctx 里的租户 ID |
| `ValidID(id)` | 租户 ID 是否合法：1~64 个字符，第一个是字母或数字，其余是字母、数字或 `_` `.` `@` `+` `-` |
| `Key` | `x-tenant-id` |
| `ErrNotFound`、`ErrInvalidID` | 没有租户、ID 不合法 |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mtenant
```

## 测试

```bash
go test ./mtenant/...
```

`example_test.go` 里的例子带 `// Output:`，会作为测试运行。测试自己的 handler 时用 `httptest` 设好请求头，或者直接用 `WithID` 把租户 ID 放进请求的 ctx。
