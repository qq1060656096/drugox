# Chapter 6 Running several branches: multi-tenancy

[简体中文](06-multitenancy.md) | English

The library opens branches, and each branch is a tenant: books, readers and lending rules are separate per branch, and branches cannot see each other's data. This chapter uses the `tenant-db` profile to follow the tenant from the request all the way to the database, opens a new branch, and then splits your own module by tenant.

## Goal

- Know how requests, commands and messages carry the tenant.
- Know how data, messages and jobs are kept apart per tenant.
- Open a new branch.
- Split a generated module by tenant, and know what shared-database and database-per-tenant multi-tenancy each take.

## Prerequisites

- Chapter 5 (the outbox): `tenant-db` has the same modules as `standard-queue`.
- The profile adds `--queue database` and brings the tenant databases and `internal/infra/idb`, which chooses the database by tenant. `drugox new` has no tenant flag: start from this profile when you want a database per tenant. With SQLite each branch is one file: `runtime/tenant_a.db` and `runtime/tenant_b.db`.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new library-tenant-db --profile tenant-db --mod-path example.com/library
   cd library-tenant-db
   make init      # create the tables in every branch's database
   ```

2. Follow the steps in the "Example" section of the generated project's `README.en.md`:
   - the two branches have the same data IDs but different titles and lending rules;
   - query book 1 of both branches in turn: each returns its own title;
   - a request without a tenant, or with a tenant that does not exist, gets 400.

3. Read the configuration: where the tenant comes from. The `tenant` section of `config/config.yaml`:
   - `resolvers: [header]` and `header: x-tenant-id`: take the tenant ID from the request header and put it into ctx;
   - `required: false`: requests without a tenant are let through and rejected by the tenant-aware modules, so endpoints that are not per tenant keep working.

   On the command line, pass the tenant with `--tenant-id`. In messages the tenant is in the `x-tenant-id` header: taken from ctx when sending, put back into ctx when handling.

4. Read the code: choosing the database by tenant. Each module declares in its `data` package, with the constant `Tenancy`, how its data is split by tenant; in this example all three modules use `idb.TenantDBs`. Reads and writes go through `internal/infra/idb`, which uses the tenant ID in ctx to pick the database `tenant_<tenant ID>`. Each of the following returns `idb.ErrUnknownTenant`, and HTTP returns 400:
   - there is no tenant in ctx;
   - the tenant ID is not valid;
   - the tenant has no database.

   The tenant ID rule is in `TenantID` in `idb/tenant.go`: only lowercase letters, digits and `_`. The rule belongs to the project, and you can change it.

5. Read the code: jobs are per tenant too. The job `notice:relay` runs branch by branch with `Each` of `idb.DB`. No module of the project uses a cache; a tenant-aware module that needs one uses the cache bin `tenant` (`data.Tenancy.CacheBin()`), whose keys include the tenant ID automatically, so book 1 of the two branches never mixes, see [mcache: per-tenant isolation](../../mcache/README.md#按租户隔离) (in Chinese).

6. Open a new branch `c`. With SQLite each tenant is a connection in the tenant group `database.tenant`; add one like `tenant_b`:

   ```yaml
       tenant_c:
         driver: sqlite
         dsn: "runtime/tenant_c.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
         max_open_conns: 1
   ```

   Then create the tables and try it:

   ```bash
   make init                                                       # create the tables in tenant_c
   go run ./cmd/app book add --tenant-id c --isbn 9780132350884 --title "Branch c: Clean Code"
   go run ./cmd/app book list --tenant-id zzz                      # error: unknown tenant
   ```

   A running `serve` and running consumers must be restarted to load the new configuration.

7. Split your own module by tenant. The modules that `module new` generates are not split by tenant, and there is no flag for it: the table is in the shared business database (`database.default`), and the module reads and writes it directly with `a.DB.MustDefault()`, without `idb`. To split one by tenant, change it by hand to go through `idb` and declare where its data is with the constant `Tenancy` in its `data` package, the way the book module of this project does. The three modes can be mixed in one project:

   | The module's `data.Tenancy` | Where the data is | What to change |
   | --- | --- | --- |
   | none (generated modules, which do not use `idb`) | the shared business database; all tenants see the same data | — |
   | `idb.TenantRows` | the shared business database; the table has an extra `tenant_id` column, and every read and write is filtered by the current tenant | make the data layer, the wiring, the entry points and the tests go through `idb`; a column and an index in the table; filter reads and writes by tenant, fill in the tenant on create |
   | `idb.TenantDBs` | the current tenant's own database; the table has no `tenant_id` | make the data layer, the wiring, the entry points and the tests go through `idb`; move the migration to `migrations/tenant/` |

   Generate an invoice module and give it a database per branch, like the books:

   ```bash
   go tool drugox module new invoice      # the table is in the shared business database, the migration in migrations/default/
   go doc ./internal/infra/idb            # the section “把模块改成分租户”: which lines each step changes
   ```

   Changing to `idb.TenantDBs` takes 6 steps. Which lines each step changes, and to what, is in the section “把模块改成分租户” of the package documentation of `internal/infra/idb`; follow it. Here is only what each step does:

   1. `data/data.go`: add the constant `Tenancy` (`idb.TenantDBs`) and the interface `DB`, and change the database in `Data` from `*gorm.DB` to `DB`.
   2. `data/invoice.go`: put the reads and writes of every method inside the callback of `r.data.db.Use`, and use only `tx` in the callback.
   3. `module.go`: the database becomes `idb.New(a.DB, data.Tenancy)`, and `idb.Flags` adds `--tenant-id` to the command.
   4. `entry`: the commands put the tenant into ctx with `idb.CommandContext`; the command line and HTTP turn `idb.ErrUnknownTenant` into their own errors, 400 for HTTP.
   5. The migration: move it from `migrations/default/` to `migrations/tenant/`, numbered after the ones that are there.
   6. The tests: the tests of the `data` package switch to `internal/infra/idb/idbtest`, which creates the databases for the `Tenancy` and gives a ctx with a tenant.

   In this project step 5 puts the migration, which has not been applied yet, after the three of the tenant databases:

   ```bash
   f=$(ls migrations/default/*.invoice.sqlite.sql)
   mv "$f" "migrations/tenant/000004${f#*000001}"   # 000001_… becomes 000004_…
   rmdir migrations/default                         # it is empty in this project; an empty group directory does not compile
   ```

   When all 6 steps are done, check, create the tables and try it:

   ```bash
   make check                                       # format, vet, lint and unit tests
   make init                                        # create the table in every branch's database
   go run ./cmd/app invoice create --tenant-id a --name Desk
   go run ./cmd/app invoice list --tenant-id b      # "total": 0: tenant b cannot see tenant a's data
   go run ./cmd/app invoice list                    # error: missing tenant, pass --tenant-id
   ```

   The migrations of a group must be numbered without gaps, so it is easiest to make the change right after generating the module; do not move a migration that has already been applied to the shared business database.

   When changing to `idb.TenantRows` the migration stays in `migrations/default/`, and the table and the queries change as well; the steps are in the same section of the package documentation. In such a module every read and write starts from `rows()` in the `data` package, which adds `tenant_id = current tenant`. Queries you add later must start from `rows()` too: `idb` does not add the condition for you, and if you leave it out you read and write other tenants' rows.

## Expand your understanding

- **The tenant in a request is only what the client chose**: it only selects the database and is not an authorization. An authentication middleware must check that the current user belongs to the tenant and return 403 if not, see [mtenant: tenants decided by the business](../../mtenant/README.md#业务自己确定的租户) (in Chinese).
- **Other ways to resolve the tenant**: subdomain, query parameter and path, see [mtenant: resolvers](../../mtenant/README.md#识别方式) (in Chinese).
- **Adding a tenant in production**: how to create the database on MySQL, PostgreSQL, SQL Server and Oracle, how to migrate only the new database, and when it can be used, see [Deployment: databases for new tenants](../guides/deploy.md#新租户的库) (in Chinese).
- **Many tenants sharing a few business databases**: shops sign themselves up and use a token after signing in, see [Chapter 9 A SaaS starter: sign-up, login and several business databases](09-saas.en.md).
- **Details of switching databases by tenant**: how several tenant databases share one connection pool, see [mdb: multi-tenancy](../../mdb/README.md#多租户) (in Chinese).

## Related concepts

- [Architecture: from the request to the database](../architecture.md#租户从请求走到库) (in Chinese): how the tenant ID comes in, which layers it passes, and where it reaches the database.
- [mtenant](../../mtenant/README.md) (in Chinese): the middleware that resolves the tenant ID from requests.

Previous: [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md) · Next: [Chapter 7 Going live](07-ship.en.md)
