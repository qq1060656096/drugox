# Add modules to different projects

[简体中文](modules-in-projects.md) | English

`module new` is the same command in every project; how the migration is written depends on the project's `.drugox.yaml`:

| Project | Generate it with | Migration of the new module | When trying it |
| --- | --- | --- | --- |
| SQLite (default) | `drugox new shop -m example.com/shop` | `migrations/business/000001_<date>_create_products.product.sqlite.sql` | Just `make init` |
| MySQL | `drugox new shop -m example.com/shop --db mysql --cache redis` | `migrations/business/000001_<date>_create_products.product.mysql.sql` | `cp .env.example .env` and `make up` first, then `make init` |
| PostgreSQL, SQL Server, Oracle | `drugox new shop -m example.com/shop --db postgres` (or `sqlserver`, `oracle`) | `migrations/business/000001_<date>_create_products.product.postgres.sql` (or `.sqlserver.sql`, `.oracle.sql`) | As for MySQL; install Oracle Instant Client first for Oracle |
| With tenant databases | `drugox new saas -m example.com/saas --tenant-dbs` | Modules with `--with-tenant-dbs` in `migrations/tenant/`, and `make init` creates the table in every tenant's database; other modules in `migrations/business/` | For modules with tenants, add `--tenant-id <tenant>` on the command line and the `x-tenant-id` header over HTTP |
| Book example | `drugox new library -m example.com/library --example lite` | `migrations/business/000002_<date>_create_authors.author.sqlite.sql`, numbered after the `book` migration | As for SQLite |

Both kinds of multi-tenancy keep each tenant's data to itself:

```bash
# Tenants in a shared database: works in any project
go tool drugox module new product --with-tenant-rows
make init                                               # the products table gets a tenant_id column
go run ./cmd/app product create --tenant-id a --name Desk
go run ./cmd/app product list --tenant-id b             # "total": 0: tenant b does not see tenant a's data
go run ./cmd/app product list                           # Error: Missing tenant; pass it with --tenant-id

# A database per tenant: the project needs tenant databases
drugox new saas -m example.com/saas --tenant-dbs
cd saas
go tool drugox module new product --with-tenant-dbs
make init                                               # creates the products table in both tenant_a and tenant_b
go run ./cmd/app product create --tenant-id a --name Desk
curl -s -H 'x-tenant-id: a' localhost:8080/products/1   # while make run is running
```

Messages such as the missing tenant error above are in `lang.default_language`, which is `zh-CN` in a generated project, so they read "缺少租户，用 --tenant-id 指定" until it is set to `en`; see Message language in the project's `README.en.md`.

Module names, registration and configuration:

```bash
go tool drugox module new order_item                            # words joined by underscores: the table and route are order_items
go tool drugox module new person --plural people                # an irregular plural: the table and route are people
go tool drugox module new audit --no-register                   # leaves main.go alone and prints the import and audit.Module() to add
go tool drugox module new order --with-queue --no-save-config   # leaves config/config.yaml alone and prints the queue settings to add
go tool drugox module new order --with-queue --dry-run          # changes nothing and prints the files and changes it would make
```

