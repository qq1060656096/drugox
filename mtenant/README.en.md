# mtenant

[简体中文](README.md) | English

Package `mtenant` finds the tenant ID in an HTTP request: it tries several resolvers in order (request headers, subdomains, query parameters, path segments) and puts the first tenant ID found into the request's ctx, where your code gets it with `ID` or `IDInt64`. It only extracts the ID, checks its format and passes it on: it does not query a database, map tenants to databases, or decide whether the current user may access the tenant. What the ID means and who may access it are up to your code.

```go
import "github.com/qq1060656096/drugox/mtenant"
```

| Name | Use |
| --- | --- |
| `Middleware(resolvers, opts...)` | HTTP middleware that finds the tenant, in the standard `func(http.Handler) http.Handler` form |
| `Header`, `Subdomain`, `Query`, `PathSegment` | The resolvers |
| `ID(ctx)`, `IDInt64(ctx)` | Get the tenant ID: as a string, or as a positive integer written the canonical way |
| `WithID(ctx, id)` | Puts a tenant ID in: for the command line, jobs, tests, and tenants your code determines (such as the one in the login credentials) |
| `Config`, `FromConfig` | Builds resolvers from the `tenant` config section |
| `Key` | `x-tenant-id`, the one name of the tenant ID everywhere |

A project started with package `app` does not add the middleware itself: with a `tenant` section, module routes go through it first, see [app](../app/README.en.md#tenants). To choose a database by tenant, see [mdb](../mdb/README.en.md#multi-tenancy).

## Features

- **Tried in order**: resolvers form a chain; the first one that finds an ID wins and the rest are skipped. A resolver that does not apply to the request passes to the next.
- **One name everywhere**: the request header and query parameter are named `x-tenant-id` (`Key`) by default, and so are the log field added by `app` and the message header sent by `mqueue`, so one name ties them together when you investigate.
- **IDs are validated first**: an ID must be 1 to 64 characters, starting with a letter or digit, followed by letters, digits or `_` `.` `@` `+` `-`; an invalid one never reaches the ctx. This is only a transport-level check that keeps out characters that would break logs, cache keys or URLs; anything else an ID must satisfy is up to your code.
- **One way to write an integer ID**: `IDInt64` accepts only positive integers like `1` and `1024`, not `007` or `+7`, so the IDs in cache keys and logs map one to one to integers.
- **Built from config**: all four resolvers can be set in the config. Tenants that take your own logic to find, such as from login credentials or a custom domain, are put into the ctx by your own middleware with `WithID`.

## Quick start

Find the tenant in a request header and answer 400 when there is none:

```go
mw := mtenant.Middleware([]mtenant.Resolver{mtenant.Header(mtenant.Key)}, mtenant.Required(true))
r.Use(mw) // works with chi and other routers

func listOrders(w http.ResponseWriter, r *http.Request) {
	id, err := mtenant.ID(r.Context()) // the tenant ID found, such as acme
	// which database it maps to and whether the user may access it is up to your code
}
```

| Request | Result |
| --- | --- |
| `X-Tenant-ID: acme` | 200, `ID` returns `acme`; the header name is case-insensitive |
| No such header | 400 `mtenant: not found` |
| `X-Tenant-ID: bad id!` | 400 `mtenant: invalid id` |

## Resolvers

| Resolver | Where the ID comes from | Example |
| --- | --- | --- |
| `Header(name)` | A request header; none when empty | `X-Tenant-ID: acme` → `acme` |
| `Subdomain(base)` | The subdomain level right under `base`, ignoring the port, in lower case | with `base` `example.com`, both `acme.example.com` and `www.acme.example.com` give `acme` |
| `Query(name)` | A query parameter; none when empty | `?x-tenant-id=acme` → `acme` |
| `PathSegment(index)` | Path segment `index`, counted from 1 | with `index` 1, `/acme/orders` → `acme` |

Clients can put anything in request headers, query parameters, paths and subdomains, so these only **choose** a tenant and must not be taken as authorization: your auth middleware must make sure the current user belongs to the tenant, see [Tenants your code determines](#tenants-your-code-determines) below.

When resolvers are tried in order, a later one is used when the earlier ones find nothing. On the public internet, use one of `subdomain` or `path`, so the tenant is in the URL; behind a gateway or between services, use `header`. Do not put `header` last as a fallback: when the subdomain gives nothing, clients could again pick any tenant with the header. In query parameters `+` decodes to a space, so clients must write `%2B` for a `+` in an ID.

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

## Getting the tenant ID

| Function | Returns | Errors |
| --- | --- | --- |
| `ID(ctx)` | The tenant ID as a string | `ErrNotFound` without a tenant; `ErrInvalidID` for an invalid one |
| `IDInt64(ctx)` | The tenant ID as an `int64` | As `ID`; `ErrInvalidID` when it is not a positive integer written the canonical way (`0`, `007`, `+7`, `acme`) |
| `MustID(ctx)`, `MustIDInt64(ctx)` | As above | Panic on an error |

Use the `Must` versions only where a tenant is certain, such as in a job after putting the tenant in with `WithID`. When handling requests and messages use `ID` and `IDInt64`: a client sending no tenant made a request error that deserves a 400, and a panic turns it into a 500.

## Tenants your code determines

The tenant of the user in the login credentials, or a tenant looked up by custom domain, takes your own logic to find, so this package has no resolver for them: your own middleware finds the tenant and puts it into the ctx with `WithID`. Put the auth middleware after the tenant middleware, and when the request also names a tenant, check that both agree first:

```go
func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := auth.Verify(r) // your own authentication
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := r.Context()
		if id, err := mtenant.ID(ctx); err == nil && id != u.TenantID {
			http.Error(w, "forbidden", http.StatusForbidden) // the request names a tenant the user does not belong to
			return
		}
		next.ServeHTTP(w, r.WithContext(mtenant.WithID(ctx, u.TenantID)))
	})
}
```

Outside HTTP (command line, message consumers, jobs, tests), put the tenant ID into the ctx with `WithID` as well.

## Not provided

| What | Who does it |
| --- | --- |
| Which database a tenant ID maps to | `mdb` chooses the database by tenant; in a project generated with `app`, `internal/infra/bizdb` does |
| What a tenant ID means, such as digits only or lower case only | Your code checks it by its own rules after getting it; in a project generated with `app`, in `TenantID` of `internal/infra/bizdb` |
| Whether the current user may access the tenant | Your auth middleware, see [Tenants your code determines](#tenants-your-code-determines) |
| Finding the tenant from login credentials or a custom domain | Your middleware, which puts it into the ctx with `WithID` |
| Whether the tenant exists | Your code looks it up; when choosing a database by tenant and the tenant has none, `mdb` returns `ErrDatabaseNotFound` (`bizdb.ErrUnknownTenant` in a generated project) |
| Caching tenant information | Your code |

## Error handling

On an error the middleware calls the function set with `OnError` and stops handling the request. By default it writes 400 and the error text with `http.Error`; the text of an error returned by a `Resolver` also goes to the client, so use `OnError` when you do not want to expose it (`app` writes problem details instead and only logs the cause).

| Error | When |
| --- | --- |
| `ErrNotFound` | With `Required(true)`, no resolver found a tenant; the ctx given to `ID` or `IDInt64` has no tenant |
| `ErrInvalidID` | The ID found fails `ValidID`; the ID given to `IDInt64` is not a positive integer written the canonical way |
| An error returned by a `Resolver` | Passed to `OnError` as it is |
| `tenant.base_domain: mtenant: required by the subdomain resolver` and the like, starting with the config path | `Config.Validate`, `FromConfig`: a config mistake |

`Middleware` panics when `resolvers` contains nil: this is a code mistake, found at startup.

## API overview

| Name | Description |
| --- | --- |
| `Middleware(resolvers, opts...) func(http.Handler) http.Handler` | Middleware that finds the tenant ID |
| `Required(bool)`, `OnError(fn)`, `OnResolved(fn)` | Middleware options: whether a missing tenant is an error, how to write the error response, changing the ctx once found |
| `Resolver`, `ResolverFunc` | The resolver interface and its function adapter |
| `Header`, `Subdomain`, `Query`, `PathSegment` | The built-in resolvers |
| `Config`, `(Config) Validate()`, `FromConfig(Config)` | Building resolvers from config |
| `WithID(ctx, id)` | Puts the tenant ID into the ctx |
| `ID(ctx)`, `IDInt64(ctx)`, `MustID(ctx)`, `MustIDInt64(ctx)` | Get the tenant ID out of the ctx |
| `ValidID(id)` | Whether a tenant ID is valid: 1 to 64 characters, starting with a letter or digit, followed by letters, digits or `_` `.` `@` `+` `-` |
| `Key` | `x-tenant-id` |
| `ErrNotFound`, `ErrInvalidID` | No tenant, invalid ID |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mtenant
```

## Testing

```bash
go test ./mtenant/...
```

The examples in `example_test.go` have `// Output:` and run as tests. To test your own handlers, set the header with `httptest`, or put the tenant ID into the request's ctx with `WithID`.
