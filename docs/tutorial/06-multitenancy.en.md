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

4. Follow a request for branch `a`. The book, lending and notice modules all declare `const Tenancy = idb.TenantDBs` in `data`.

   - The tenant middleware puts `a` in the request context. This example trusts the header for local testing. In production, check that the caller may access the selected tenant before selecting the database.
   - `data.Tenancy.Middleware(a.DB)` selects `database.tenant.tenant_a` for this request. In `module.go`, the service constructor receives `data.Tenancy`. The service calls `s.tenancy.Transaction` and passes the callback context to the use case and hooks. Repositories always call `Tenancy.DB(ctx)`.
   - A missing, invalid or unknown tenant produces HTTP 400. There is no fallback to the shared database. `idb.TenantID` accepts 1 to 56 lowercase letters, digits or underscores.

5. Read the code: jobs are per tenant too. The job `notice:relay` runs branch by branch with `Each` of `idb.Tenancy`. No module of the project uses a cache; a tenant-aware module that needs one uses the cache bin `tenant` (`data.Tenancy.CacheBin()`), whose keys include the tenant ID automatically, so book 1 of the two branches never mixes, see [mcache: per-tenant isolation](../../mcache/README.md#按租户隔离) (in Chinese).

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

7. Split your own module by tenant. The modules that `module new` generates are not split by tenant, and there is no flag for it: the table is in the shared business database (`database.default.default`), and the module reads and writes it directly with `mdb.Default.DB(ctx)`, without `idb`. To split one by tenant, change it by hand to go through `idb` and declare where its data is with the constant `Tenancy` in its `data` package, the way the book module of this project does. The three modes can be mixed in one project:

   | The module's `data.Tenancy` | Where the data is | What to change |
   | --- | --- | --- |
   | none (generated modules, which do not use `idb`) | the shared business database; all tenants see the same data | — |
   | `idb.TenantRows` | the shared business database; the table has an extra `tenant_id` column, and every read and write is filtered by the current tenant | make the data layer, the wiring, the entry points and the tests go through `idb`; a column and an index in the table; filter reads and writes by tenant, fill in the tenant on create |
   | `idb.TenantDBs` | the current tenant's own database; the table has no `tenant_id` | make the data layer, the wiring, the entry points and the tests go through `idb`; move the migration to `migrations/tenant/` |

   Generate an invoice module and give it a database per branch, like the books:

   ```bash
   drugox module new invoice      # the table is in the shared business database, the migration in migrations/default/
   go doc ./internal/infra/idb            # the section “把模块改成分租户”: database selection and test examples
   ```

   Use the book module and the `idb` package documentation as references. All paths below start in `internal/module/invoice/`.

   1. In `data/data.go`, import `"example.com/library/internal/infra/idb"` and declare `const Tenancy = idb.TenantDBs`.
   2. In `data/invoice.go`, replace `mdb.Default.DB(ctx)` with `Tenancy.DB(ctx)` and remove the unused `mdb` import. In `service/invoice.go`, replace the `mdb` import with `"example.com/library/internal/infra/idb"`. Add a `tenancy idb.Tenancy` field to `InvoiceService`. Accept `tenancy idb.Tenancy` as the second parameter of `NewInvoiceService` and set `tenancy: tenancy` in the struct literal. In `UpdateInvoice`, replace `mdb.Default.Transaction` with `s.tenancy.Transaction`. In `module.go`, use `service.NewInvoiceService(uc, data.Tenancy)`.
   3. In `module.go`, import `idb`. Keep the `a.DB == nil` check in `Boot` and remove the call to `a.DB.Default()`. Replace the `Routes` and `Commands` fields with the following. `data.Tenancy.Command(a)` defers selecting the database until the command runs.

      ```go
      Routes: func(r chi.Router, a *app.App) {
          entry.NewHTTP(svc).Routes(r.With(data.Tenancy.Middleware(a.DB)))
      },
      Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
          cmd := entry.Command(lctx, data.Tenancy.Command(a), func() *service.InvoiceService { return svc })
          idb.Flags(lctx, cmd, data.Tenancy)
          return []*cobra.Command{cmd}
      },
      ```

   4. In `entry/cmd.go`, add `commandContext func(*cobra.Command) (context.Context, error)` between `lctx` and `svc` in the signatures of `Command`, `createCommand`, `getCommand` and `listCommand`. Pass `commandContext` as the second argument to all three constructors in `cmd.AddCommand`. Replace `ctx := cmd.Context()` in each `RunE` with the following.

      ```go
      ctx, err := commandContext(cmd)
      if err != nil {
          return err
      }
      ```

      The middleware and the command helper reject an unknown tenant before calling the service. For errors returned later, follow the book module’s `idb.ErrUnknownTenant` handling in `httpError` and `cmdError`. For a module with consumers or jobs, use `data.Tenancy.Consumer` or `data.Tenancy.Each`.

   5. From the project root, move the **unapplied** migration after the three existing tenant migrations.

      ```bash
      for f in migrations/default/000001_*.invoice.sqlite.sql; do
        mv "$f" "migrations/tenant/000004${f#*/default/000001}"
      done
      rmdir migrations/default
      ```

   6. In `entry/cmd_test.go`, `entry/http_test.go` and `service/invoice_test.go`, import `idb` and pass `idb.NoTenant` as the second argument of `NewInvoiceService` when using the in-memory repository. Keep the default test database bindings for these tests. In `TestUpdateInvoiceRollback`, pass `data.Tenancy` instead. Replace the `mdb` import with `tenanttest "example.com/library/internal/infra/idb/idbtest"` and use `dbs := tenanttest.Open(t, data.Tenancy)` and `ctx := tenanttest.Context(t, dbs, data.Tenancy)` to bind a real tenant database.

      In `entry/cmd_test.go`, pass `idb.CommandContext` as the second argument to `Command`. In `data/invoice_test.go`, remove the `mdb` import and change the test helper import to `"example.com/library/internal/infra/idb/idbtest"`. Replace the first three lines of `TestRepo` with these lines.

      ```go
      dbs := idbtest.Open(t, Tenancy)
      repo := NewInvoiceRepo()
      ctx := idbtest.Context(t, dbs, Tenancy)
      ```

   Format and test the module, then check that the branches are isolated.

   ```bash
   gofmt -w internal/module/invoice
   make check                                       # format, vet, lint and unit tests
   make init                                        # create the table in every branch's database
   go run ./cmd/app invoice create --tenant-id a --name Desk
   go run ./cmd/app invoice list --tenant-id b      # "total": 0: tenant b cannot see tenant a's data
   go run ./cmd/app invoice list                    # error: missing tenant, pass --tenant-id
   ```

   The migrations of a group must be numbered without gaps, so it is easiest to make the change right after generating the module; do not move a migration that has already been applied to the shared business database.

   When changing to `idb.TenantRows` the migration stays in `migrations/default/`, and the table and the queries change as well; the steps are in the same section of the package documentation. In such a module every read and write starts from `rows(db)` in the `data` package, which adds `tenant_id = current tenant`. Queries you add later must start from `rows(db)` too: `idb` does not add the condition for you, and if you leave it out you read and write other tenants' rows.

## Expand your understanding

- **The tenant in a request is only what the client chose**: it only selects the database and is not an authorization. An authentication middleware must check that the current user belongs to the tenant and return 403 if not, see [mtenant: tenants decided by the business](../../mtenant/README.md#业务自己确定的租户) (in Chinese).
- **Other ways to resolve the tenant**: subdomain, query parameter and path, see [mtenant: resolvers](../../mtenant/README.md#识别方式) (in Chinese).
- **Adding a tenant in production**: how to create the database on MySQL, PostgreSQL, SQL Server and Oracle, how to migrate only the new database, and when it can be used, see [Deployment: databases for new tenants](../guides/deploy.md#新租户的库) (in Chinese).
- **Many tenants sharing a few business databases**: shops sign themselves up and use a token after signing in, see [Build a SaaS from scratch](../saas/README.en.md).
- **Switching databases by tenant** lets several tenant databases share a connection pool. See [multi-tenancy in mdb](../../mdb/README.en.md#multi-tenancy).

## Related concepts

- [Architecture: from the request to the database](../architecture.md#租户从请求走到库) (in Chinese): how the tenant ID comes in, which layers it passes, and where it reaches the database.
- [mtenant](../../mtenant/README.md) (in Chinese): the middleware that resolves the tenant ID from requests.

Previous: [Chapter 5 Availability notices: the outbox and background jobs](05-outbox.en.md) · Next: [Chapter 7 Going live](07-ship.en.md)
