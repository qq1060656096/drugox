# Chapter 6 Running several branches: multi-tenancy

[简体中文](06-multitenancy.md) | English

The library opens branches, and each branch is a tenant: books, readers and lending rules are separate per branch, and branches cannot see each other's data. This chapter uses the `saas` example to follow the tenant from the request all the way to the database, opens a new branch, and then picks a multi-tenancy mode for your own module.

## Goal

- Know how requests, commands and messages carry the tenant.
- Know how data, cache and messages are kept apart per tenant.
- Open a new branch.
- Choose between shared-database and database-per-tenant multi-tenancy for your own module.

## Prerequisites

- Chapter 5 (the outbox): `saas` has the same modules as `plus`.
- The example adds `--tenant-dbs --cache memory --queue database`. With SQLite each branch is one file: `runtime/tenant_a.db` and `runtime/tenant_b.db`.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-saas --example saas --mod-path example.com/library
   cd library-saas
   make init      # create the tables in every branch's database
   ```

2. Follow the steps in the "Example: saas" section of the generated project's `README.en.md`:
   - the two branches have the same data IDs but different titles and lending rules;
   - query book 1 of both branches in turn: each returns its own title;
   - a request without a tenant, or with a tenant that does not exist, gets 400.

3. Read the configuration: where the tenant comes from. The `tenant` section of `config/config.yaml`:
   - `resolvers: [header]` and `header: x-tenant-id`: take the tenant ID from the request header and put it into ctx;
   - `required: false`: requests without a tenant are let through and rejected by the tenant-aware modules, so endpoints that are not per tenant keep working.

   On the command line, pass the tenant with `--tenant-id`. In messages the tenant is in the `x-tenant-id` header: taken from ctx when sending, put back into ctx when handling.

4. Read the code: choosing the database by tenant. Each module declares in its `data` package, with the constant `Tenancy`, how its data is split by tenant; in this example all three modules use `bizdb.TenantDBs`. Reads and writes go through `internal/infra/bizdb`, which uses the tenant ID in ctx to pick the database `tenant_<tenant ID>`. Each of the following returns `bizdb.ErrUnknownTenant`, and HTTP returns 400:
   - there is no tenant in ctx;
   - the tenant ID is not valid;
   - the tenant has no database.

   The tenant ID rule is in `TenantID` in `bizdb/tenant.go`: only lowercase letters, digits and `_`. The rule belongs to the project, and you can change it.

5. Read the code: the cache and jobs are per tenant too. Tenant-aware modules use the cache bin `tenant`, whose keys include the tenant ID automatically, so book 1 of the two branches never mixes, see [mcache: per-tenant isolation](../../mcache/README.md#按租户隔离) (in Chinese). The job `notice:relay` runs branch by branch with `bizdb.Each`.

6. Open a new branch `c`. With SQLite each tenant is a connection in the tenant group `database.tenant`; add one like `tenant_b`:

   ```yaml
       tenant_c:
         driver: sqlite
         dsn: "runtime/tenant_c.db?_journal_mode=WAL&_busy_timeout=5000"
         max_open_conns: 1
   ```

   Then create the tables and try it:

   ```bash
   make init                                                       # create the tables in tenant_c
   go run ./cmd/app book add --tenant-id c --isbn 9780132350884 --title "Branch c: Clean Code"
   go run ./cmd/app book list --tenant-id zzz                      # error: unknown tenant
   ```

   A running `serve` and running consumers must be restarted to load the new configuration.

7. Choose a multi-tenancy mode for your own module. Modes can be mixed in one project:

   | Flag | Where the data is | The project needs |
   | --- | --- | --- |
   | none | the shared business database; all tenants see the same data | — |
   | `--with-tenant-rows` | the shared business database; the table has an extra `tenant_id` column, and every read and write is filtered by the current tenant | any project |
   | `--with-tenant-dbs` | the current tenant's own database; the table has no `tenant_id` | a project generated with `drugox new --tenant-dbs` |

   ```bash
   go tool drugox module new order --with-tenant-rows
   go tool drugox module new invoice --with-tenant-dbs   # migrations go to migrations/tenant/
   make init
   go run ./cmd/app order create --tenant-id a --name Desk
   go run ./cmd/app order list --tenant-id b             # "total": 0: tenant b cannot see tenant a's data
   go run ./cmd/app order list                           # error: missing tenant, pass --tenant-id
   ```

   In a `--with-tenant-rows` module, every generated read and write starts from `rows()` in the `data` package, which adds `tenant_id = current tenant`. Queries you add must start from `rows()` too: `bizdb` does not add the condition for you, and if you leave it out you read and write other tenants' rows.

## Expand your understanding

- **The tenant in a request is only what the client chose**: it only selects the database and is not an authorization. An authentication middleware must check that the current user belongs to the tenant and return 403 if not, see [mtenant: tenants decided by the business](../../mtenant/README.md#业务自己确定的租户) (in Chinese).
- **Other ways to resolve the tenant**: subdomain, query parameter and path, see [mtenant: resolvers](../../mtenant/README.md#识别方式) (in Chinese).
- **Adding a tenant in production**: how to create the database on MySQL, PostgreSQL, SQL Server and Oracle, how to migrate only the new database, and when it can be used, see [Deployment: databases for new tenants](../guides/deploy.md#新租户的库) (in Chinese).
- **Details of switching databases by tenant**: how several tenant databases share one connection pool, see [mdb: multi-tenancy](../../mdb/README.md#多租户) (in Chinese).

## Related concepts

- [Architecture: from the request to the database](../architecture.md#租户从请求走到库) (in Chinese): how the tenant ID comes in, which layers it passes, and where it reaches the database.
- [mtenant](../../mtenant/README.md) (in Chinese): the middleware that resolves the tenant ID from requests.

Previous: [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md) · Next: [Chapter 7 Going live](07-ship.en.md)
