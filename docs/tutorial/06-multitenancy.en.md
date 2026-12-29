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
- The profile adds `--queue database` and brings the tenant databases and `internal/infra/idb`, which chooses the database by tenant. `drugox new` has no tenant flag: start from this profile when you want a database per tenant. If you already have a project, see [Turning an existing single-tenant project into a multi-tenant one](#turning-an-existing-single-tenant-project-into-a-multi-tenant-one). With SQLite each branch is one file: `runtime/tenant_a.db` and `runtime/tenant_b.db`.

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

### Turning an existing single-tenant project into a multi-tenant one

Step 7 needs `internal/infra/idb`, which projects generated from other profiles do not have. Copy it from a `tenant-db` reference project, change the modules as in step 7, then hand the existing data to the first tenant. The example is a `lite` project: the existing books go to tenant `a`, and a tenant `b` is opened. Back up the database first.

1. In the project root, generate the reference project with the same `--mod-path` and `--name` as your project, and add `--db <database>` unless it uses SQLite. Copy `idb`:

   ```bash
   drugox new /tmp/ref --profile tenant-db --mod-path example.com/library --name library
   cp -R /tmp/ref/internal/infra/idb internal/infra/
   ```

2. From the reference project's `config/config.yaml`, copy the `tenant` group under `database` and the top-level `tenant` section. If a module you split uses the cache, copy `cache.bins.tenant` as well. Also copy the 6 tenant messages in `translations/zh-CN.toml`. Unless the project uses SQLite, add `DB_TENANT_A_DSN` and `DB_TENANT_B_DSN` to `.env` and `.env.example`.

3. Change every module you want to split as in step 7, but leave the migrations alone for now. book and lending are the same modules as in the reference project, so you can compare them:

   ```bash
   diff -ru internal/module/book /tmp/ref/internal/module/book
   ```

   `go vet ./...` and `make test` must pass afterwards.

4. Migrations and data. When every module is split, the existing database goes to tenant `a` as a whole and no rows are moved:

   - Move the migrations to the tenant group:

     ```bash
     git mv migrations/default migrations/tenant
     ```

   - Stop every process and point `tenant_a` at the existing database. On MySQL and the others, set `DB_TENANT_A_DSN` to the DSN you already use: the connection name decides which tenant it is, so the database keeps its name. On SQLite, copy the file:

     ```bash
     cp runtime/app.db runtime/tenant_a.db
     ```

   - In the database of tenant `a`, move the migration records to the `tenant` group. Without this, `make init` runs the migrations that create the tables again and reports that a table already exists:

     ```sql
     UPDATE mmigrate_applied SET group_name = 'tenant' WHERE group_name = 'default';
     ```

   - Create the databases of the other tenants, then run `make init` to create the tables. SQLite creates its files itself.

5. Check the result: only tenant `a` sees the existing books, and a request without a tenant returns 400.

   ```bash
   go run ./cmd/app book list --tenant-id a
   go run ./cmd/app book list --tenant-id b         # "total": 0
   ```

Before the change, make every client send `x-tenant-id: a`: the old version does not know this header, so sending it does no harm, and after the switch every request without it fails.

When only some modules are split, the existing database stays as the shared business database. Replace step 4 with this:

- Do not move migrations in `migrations/default/` that have been applied. **Copy** the migrations of the modules you split to `migrations/tenant/`, number them without gaps from `000001`, and run `make init` to create empty tables in every tenant's database.
- Stop every process and copy the existing rows with their IDs into the database of tenant `a`:

  ```sql
  -- MySQL
  INSERT INTO tenant_a.books SELECT * FROM library.books;
  -- SQLite: open runtime/tenant_a.db with sqlite3
  ATTACH 'runtime/app.db' AS shared;
  INSERT INTO books SELECT * FROM shared.books;
  ```

- Once everything works, add a migration to the `default` group that drops the old table. The module now has migrations in both groups, so tell `migrate new` which one with `--group`.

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
