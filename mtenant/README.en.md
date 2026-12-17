# mtenant

[简体中文](README.md) | English

Package `mtenant` finds the tenant ID in an HTTP request: it tries several resolvers in order (login credentials, custom domains, subdomains, the URL, request headers) and puts the first tenant ID found into the request's ctx. It only extracts the ID: it does not query a database, map tenants to databases, or decide whether the current user may access the tenant.

```go
import "github.com/qq1060656096/drugox/mtenant"
```

| Name | Use |
| --- | --- |
| `Middleware(resolvers, opts...)` | HTTP middleware that finds the tenant, in the standard `func(http.Handler) http.Handler` form |
| `Header`, `Subdomain`, `Query`, `PathSegment`, `Host`, `Credential` | The resolvers |
| `IDFromContext(ctx)` | Gets the tenant ID found |
| `Config`, `FromConfig` | Builds resolvers from the `tenant` config section |
| `Key` | `x-tenant-id`, the one name of the tenant ID everywhere |

A project started with package `app` does not add the middleware itself: with a `tenant` section, module routes go through it first, see [app](../app/README.en.md#tenants). To choose a database by tenant, see [mdb](../mdb/README.en.md#multi-tenancy).

## Features

- **Tried in order**: resolvers form a chain; the first one that finds an ID wins and the rest are skipped. A resolver that does not apply to the request passes to the next.
- **One name everywhere**: the request header and query parameter are named `x-tenant-id` (`Key`) by default, and so are the log field added by `app` and the message header sent by `mqueue`, so one name ties them together when you investigate.
- **IDs are validated first**: an ID must be 1 to 64 letters, digits, `_` or `-`; an invalid one never reaches the ctx.
- **Built from config**: request headers, subdomains, query parameters and path segments can be set in the config; login credentials and custom domains need a function from your code and are combined with the configured ones in code.

## Quick start

Find the tenant in a request header and answer 400 when there is none:

```go
mw := mtenant.Middleware([]mtenant.Resolver{mtenant.Header(mtenant.Key)}, mtenant.Required(true))
r.Use(mw) // works with chi and other routers

func listOrders(w http.ResponseWriter, r *http.Request) {
	id, _ := mtenant.IDFromContext(r.Context()) // the tenant ID found, such as acme
	// which database it maps to and whether the user may access it is up to your code
}
```

| Request | Result |
| --- | --- |
| `X-Tenant-ID: acme` | 200, `IDFromContext` returns `acme`; the header name is case-insensitive |
| No such header | 400 `mtenant: not found` |
| `X-Tenant-ID: bad id!` | 400 `mtenant: invalid id` |

## Resolvers

| Resolver | Where the ID comes from | Example |
| --- | --- | --- |
| `Header(name)` | A request header; none when empty | `X-Tenant-ID: acme` → `acme` |
| `Subdomain(base)` | The subdomain level right under `base`, ignoring the port, in lower case | with `base` `example.com`, both `acme.example.com` and `www.acme.example.com` give `acme` |
| `Query(name)` | A query parameter; none when empty | `?x-tenant-id=acme` → `acme` |
| `PathSegment(index)` | Path segment `index`, counted from 1 | with `index` 1, `/acme/orders` → `acme` |
| `Host(lookup)` | Custom domains: your code looks up the host name, given without port or trailing dot, in lower case | `shop.acme.com` → `acme` |
| `Credential(fn)` | Login credentials: your code reads the identity the auth middleware put into the ctx | the user's tenant |

Clients can put anything in request headers, query parameters, paths and subdomains, so these only **choose** a tenant and must not be taken as authorization. To keep users to their own tenant, use `Credential` or check in your code.

For your own resolver, implement `Resolver` or wrap a function with `ResolverFunc`: return `ok` true when the ID is found; return false when the resolver does not apply, to pass to the next one; return an error to stop. The middleware validates the ID returned.

## Config

```yaml
tenant:
  resolvers: [header, subdomain]   # tried in order; header, subdomain, query or path
  required: false                  # true: an error when no tenant is found
  header: x-tenant-id              # for header, default x-tenant-id
  base_domain: example.com         # for subdomain, required: acme.example.com → acme
  query_param: x-tenant-id         # for query, default x-tenant-id: ?x-tenant-id=acme
  path_segment: 1                  # for path, required: segment 1 of /acme/orders → acme
```

```go
var cfg mtenant.Config
if err := src.Decode("tenant", &cfg); err != nil {
	return err
}
resolvers, err := mtenant.FromConfig(cfg) // validates first and returns every error at once
if err != nil {
	return err
}
r.Use(mtenant.Middleware(resolvers, mtenant.Required(cfg.Required)))
```

`Validate` (called by `FromConfig`) checks the resolver names, `base_domain` when `subdomain` is used and `path_segment` when `path` is used, and returns all the errors at once with `errors.Join`.

## Combining in code

Login credentials and custom domains can only be built in code. In the example below credentials come first, then subdomains, then the request header; `Credential` depends on the auth result, so the tenant middleware goes after the auth middleware:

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
		return log.WithAttrs(ctx, slog.String(mtenant.Key, id)) // add the tenant ID to this request's logs
	}),
))
```

Outside HTTP (command line, message consumers, tests), put the tenant ID into the ctx with `WithID`.

## Not provided

| What | Who does it |
| --- | --- |
| Which database a tenant ID maps to | `mdb` chooses the database by tenant; in a project generated with `app`, `internal/infra/bizdb` does |
| Whether the current user may access the tenant | Your code: take it from the login credentials with `Credential`, or check after resolving |
| Whether the tenant exists | Your code looks it up; when choosing a database by tenant and the tenant has none, `mdb` returns `ErrDatabaseNotFound` (`bizdb.ErrUnknownTenant` in a generated project) |
| Caching tenant information | Your code |

## Error handling

On an error the middleware calls the function set with `OnError` and stops handling the request. By default it writes 400 and the error text with `http.Error`; the text of an error returned by a `Resolver` also goes to the client, so use `OnError` when you do not want to expose it (`app` writes problem details instead and only logs the cause).

| Error | When |
| --- | --- |
| `ErrNotFound` | With `Required(true)`, no resolver found a tenant |
| `ErrInvalidID` | The ID found fails `ValidID` |
| An error returned by a `Resolver` | Passed to `OnError` as it is |
| `tenant.base_domain: mtenant: required by the subdomain resolver` and the like, starting with the config path | `Config.Validate`, `FromConfig`: a config mistake |

`Middleware` panics when `resolvers` contains nil, and `Host` and `Credential` panic on a nil function: these are code mistakes, found at startup.

## API overview

| Name | Description |
| --- | --- |
| `Middleware(resolvers, opts...) func(http.Handler) http.Handler` | Middleware that finds the tenant ID |
| `Required(bool)`, `OnError(fn)`, `OnResolved(fn)` | Middleware options: whether a missing tenant is an error, how to write the error response, changing the ctx once found |
| `Resolver`, `ResolverFunc` | The resolver interface and its function adapter |
| `Header`, `Subdomain`, `Query`, `PathSegment`, `Host`, `Credential` | The built-in resolvers |
| `Config`, `(Config) Validate()`, `FromConfig(Config)` | Building resolvers from config |
| `WithID(ctx, id)`, `IDFromContext(ctx)` | Putting the tenant ID into the ctx and getting it out |
| `ValidID(id)` | Whether a tenant ID is valid: 1 to 64 letters, digits, `_` or `-` |
| `Key` | `x-tenant-id` |
| `ErrNotFound`, `ErrInvalidID` | No tenant found, invalid ID |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mtenant
```

## Testing

```bash
go test ./mtenant/...
```

The examples in `example_test.go` have `// Output:` and run as tests. To test your own handlers, set the header with `httptest`, or put the tenant ID into the request's ctx with `WithID`.
