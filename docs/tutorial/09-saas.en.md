# Chapter 9 A SaaS starter: sign-up, login and several business databases

[简体中文](09-saas.md) | English

In chapter 6 someone opens each tenant by hand, and each tenant has its own database. This chapter looks at another kind of SaaS: shops sign themselves up, several of them share one business database, and each manages its own goods with a token after signing in. The `saas` profile is a starting point for this; it is not a book example. This chapter uses it to see why the data is split this way, how sign-up assigns a database to a shop, and how a request gets from its token to the business database, and then moves your own module into the business databases.

## Goal

- Know why there is a shared database and several business databases, and which data goes where.
- Know how sign-up assigns a business database.
- Know how a request gets from its token to the business database, and what keeps two shops in one database apart.
- Add a business database.
- Move a generated module into the business databases, with its API behind login.

## Prerequisites

- Chapters 1 and 2: you can generate a project and know the four layers of a module. You do not need chapters 3 to 7 first.
- The default is SQLite, with no external services: the shared database is `runtime/app.db`, and the business databases are `runtime/shop_biz_01.db` and `runtime/shop_biz_02.db`. Add `--db` for another database.
- Every command of this profile needs the environment variable `OAUTH_SIGNING_SECRET`, the key that signs the tokens. A value for development is in `.env.example`; copy that file to `.env` to have it.

## Steps

1. Generate the project and initialize it:

   ```bash
   drugox new shop --profile saas --mod-path example.com/shop
   cd shop
   cp .env.example .env   # required: without the signing key even make init fails
   make init              # create the tables in the shared database and both business databases
   ```

2. Follow the steps in the "Example" section of the generated project's `README.en.md`, and watch for these:
   - shops A and B go to `shop_biz_01`, and C goes to `shop_biz_02`;
   - A's item is number 1, B's is 2, and C's is 1 again;
   - asking for another shop's item ID gives 404, the same as an item that does not exist;
   - with another shop's tenant ID in the request header, you still see your own goods.

3. Look at how the data is split. The two directories under `migrations/` are the two kinds of database:

   | Database | How many | What is in it | Why |
   | --- | --- | --- | --- |
   | the shared database, `migrations/default/` | one | tenants, accounts, verification codes, refresh tokens, number sequences | at login the shop's business database is not known yet; mobile numbers and tenant codes must be unique across the whole platform |
   | the business databases, `migrations/business/` | several, with the same tables | goods | it grows with the shops; when one database cannot hold it, add another |

   Compared with `tenant-db` in chapter 6: `tenant-db` has one database per tenant, which keeps tenants furthest apart, but more tenants mean more databases to create and migrate. Here one business database holds several shops and you decide how many databases there are; the cost is that a table has other shops' rows in it, so every query must carry `tenant_id`.

4. Read the code: how sign-up assigns a database. Start from `Register` in `internal/module/tenants/data/register.go`. It does the following in one transaction in the shared database:
   1. use up the verification code;
   2. pick a business database at random from those that are registered, accept new tenants and are in this process's configuration;
   3. check that the mobile number and the tenant code are not taken, and issue a code such as `GS000001` when none was given;
   4. create the tenant, with the name of the chosen database in `tenant.db_name`;
   5. create the first account, whose login name is the mobile number.

   If any step fails, everything is rolled back; the verification code is not used up either and still works. Sign-up writes nothing to the business database, so one transaction is enough.

   Which databases accept new tenants is decided with the command `tenants database`, not in the configuration: the configuration says which databases can be reached, and the registration says whether new shops may go in. When there is none, sign-up returns 503 with the code `NO_DATABASE_AVAILABLE`.

5. Read the code: how a request gets from its token to the business database. Take `GET /goods/1`:

   ```text
   Authorization: Bearer <access token>
     → oauth.RequireLogin   verify the signature, check the tenant and the account, put the tenant ID into ctx and the log fields
     → entry → service → biz
     → rows() in data       add the condition tenant_id = current tenant
     → Use of idb.DB        look up tenant.db_name in the shared database and switch to that business database
   ```

   - Each module attaches the middleware itself, see `internal/module/goods/module.go`: `Requires` lists `oauth`, `Boot` gets the middleware, and `Routes` calls `r.Use` before registering the routes.
   - The tenant comes only from the token. The access token is signed, so the client cannot change the tenant in it; anyone can fill in the request header of chapter 6, which is why you have to add authentication there.
   - Every request looks up the tenant and the account, so once a shop is disabled its next request is refused, without waiting for the token to expire.
   - `internal/infra/idb` only chooses the database and adds no conditions. What keeps shops in the same database apart is `rows()` in `internal/module/goods/data/goods.go`. `TestTenantIsolation` in `goods_test.go` checks that shops in the same database and in another one cannot read, change or delete the rows.

   A module declares how its data is split with the constant `Tenancy` in its `data` package: `goods` is `idb.TenantShards`, in the business databases; `account` is `idb.TenantRows`, in the shared database and also split by `tenant_id`.

6. Add a business database `shop_biz_03`: follow the "Add a business database" section of the generated project's `README.en.md`. When you are done, run:

   ```bash
   go run ./cmd/app tenants database list   # shop_biz_03 is there, "configured": true, "tenant_count": 0
   ```

   Registering comes last: if you register first, a shop may already be assigned to the new database while a process that has not restarted does not know it, and that shop's requests return 500.

7. Move your own module into the business databases. Generate an invoice module:

   ```bash
   go tool drugox module new invoice      # the table is in the shared database, the migration in migrations/default/, and the API needs no login
   go doc ./internal/infra/idb            # the section “把模块改成放在业务库里”: which lines each step changes
   ```

   Which lines each step changes, and to what, is in that section of the package documentation (in Chinese); follow it. Here is only what each step does:

   1. The migration: move it from `migrations/default/` to `migrations/business/`, and add the `tenant_id` column and an index.
   2. `data/data.go`: add the constant `Tenancy` (`idb.TenantShards`) and the interface `DB`.
   3. `data/invoice.go`: add `rows()` and start every read and write from it; fill in `tenant_id` on create.
   4. `module.go`: the database becomes `idb.New(a.DB, data.Tenancy)`, and `oauth.RequireLogin` is attached.
   5. The command line: nobody is signed in there, so there is no tenant; remove it.
   6. The tests: the tests of the `data` package switch to `internal/infra/idb/idbtest`, with a new test that tenants are kept apart.

   The commands that move the file in step 1:

   ```bash
   f=$(ls migrations/default/*.invoice.sqlite.sql)
   mv "$f" "migrations/business/000002${f#*000006}"   # 000006_… becomes 000002_…
   ```

   When everything is changed, check, create the tables and start the server:

   ```bash
   make check     # format, vet, lint and unit tests
   make init      # create the table in every business database
   make run
   ```

   Try it with the tokens you got by signing in during step 2; sign in again if `$A` and `$B` have expired:

   ```bash
   curl -s localhost:8080/invoices -H "Authorization: Bearer $A" --json '{"name":"Desk"}'   # 201
   curl -s localhost:8080/invoices -H "Authorization: Bearer $B"   # "total":0: B cannot see A's
   curl -s localhost:8080/invoices                                 # 401
   ```

## Expand your understanding

- **What to add before going live**: an SMS service, your own signing key, locking after wrong passwords, limits per IP and cleaning up expired data. The profile does none of these; see the "Before you go live" section of the generated project's `README.en.md`.
- **How the front end refreshes tokens**: a refresh token works only once. Presenting it again within 10 seconds gives another new pair, which covers two tabs refreshing at once and automatic retries; after that it revokes the whole login. The front end must make sure only one refresh request runs at a time.
- **Signed in does not mean allowed**: `oauth.RequireLogin` only checks that someone is signed in and which shop they belong to, not what the account may do. Roles and permissions are up to the project; get the current account with `mhttpx.AccountFromContext`, see [mhttpx: authentication](../../mhttpx/README.md#鉴权) (in Chinese).
- **Adding a business database in production**: how to migrate only the new database, see [Deployment: databases for new tenants](../guides/deploy.md#新租户的库) (in Chinese).
- **How several business databases share one connection pool**: see [mdb: multi-tenancy](../../mdb/README.md#多租户) (in Chinese).

## Related concepts

- [Architecture: from the request to the database](../architecture.md#租户从请求走到库) (in Chinese): both kinds of multi-tenancy side by side.
- [Chapter 6 Running several branches: multi-tenancy](06-multitenancy.en.md): a database per tenant.
- [Troubleshooting](../guides/troubleshooting.md) (in Chinese): what to check first when sign-up returns 503 or requests return 500.

Previous: [Chapter 8 Connecting a legacy system: consuming an existing Kafka](08-existing-kafka.en.md) · Next: [Chapter 10 A WeCom bot: answering questions with an agent CLI on your machine](10-wecom-bot.en.md)
