# 升级 drugox

这篇讲怎么把一个已经生成的项目升级到新版本的 drugox。先记住两点：

- **升级只换框架，不换生成的代码。** `app` 和各组件包随 `go.mod` 里的版本变；项目里生成出来的文件（`Makefile`、`Dockerfile`、配置、`internal/infra/` 下的基础库、各个模块）属于项目，不会跟着变，要不要照新版本改由你决定。
- **0.x 不保证兼容。** drugox 还在 0.x，版本之间（包括同一个 0.y.x 里的版本）配置项、命令和 API 都可能改名或删掉，升级前先看改了什么。

命令在生成项目的根目录运行。

## 版本在哪里

生成的项目，`go.mod` 里有两行：

```text
require github.com/qq1060656096/drugox v0.4.1
tool github.com/qq1060656096/drugox/cmd/drugox
```

`tool` 指令让 `go tool drugox` 用的就是 `require` 里的版本，所以在项目里生成模块和迁移，总是和项目依赖的框架一致。全局装的 `drugox` 版本不同时，`module new` 会报错并提示改用 `go tool drugox`。

查看版本：

```bash
go list -m github.com/qq1060656096/drugox   # 项目依赖的版本
go tool drugox version                      # 项目里的命令行，和上面一致
```

## 升级步骤

**1. 看改了什么。** 发布的版本是仓库的 tag，两个版本之间的改动看提交记录（在 drugox 仓库里执行），`<旧版本>` 是项目现在依赖的版本，`<新版本>` 是要升到的版本。提交信息按 Conventional Commits 写，类型后面带 `!` 的（如 `feat(mdb)!:`）是不兼容的改动，升级时逐条看：

```bash
git log --oneline <旧版本>..<新版本> | grep '!:'
```

`fix(templates)` 修的是生成的代码，已经生成的项目不会跟着变，要照着自己改。

**2. 换版本。**

```bash
go get github.com/qq1060656096/drugox@<新版本>
go mod tidy
```

`go tool drugox` 跟着一起换，不用另外装。

**3. 检查。**

```bash
make check                        # 格式、vet、lint、单元测试
go run ./cmd/app config check     # 新版本可能加了配置项、改了校验，不通过时启动也会失败
go run ./cmd/app migrate status   # 数据库的状态，升级本身不加迁移
go run ./cmd/app version          # drugox 一行是新版本
```

用数据库或 Kafka 做队列的项目，再用 `queue topic create --all --dry-run`、`queue consumer list` 看队列的配置是否还对得上；都没问题后启动 `serve` 访问 `/readyz`，并运行一次 `queue consumer run`。

编译不过、配置校验不过时，按错误改项目的代码和配置；改名的地方在提交记录里能找到。从 0.4.0 升上来的照[从 0.4.0 升级](#从-040-升级)改，从 0.3 升上来的先照[从 0.3 升级到 0.4](#从-03-升级到-04) 改，再看前一节。

**4. 对照新版本生成的文件（按需）。** 生成的文件不会自动更新。想用新版本的 profile 里的改进（`Makefile` 的新目标、`Dockerfile` 的改动、新的配置写法）时，用新版本的命令行、同样的参数生成一个参照项目，再对比。profile 内嵌在命令行里，所以要运行新版本的 `drugox`，不能只改 `--drugox-version`：

```bash
go run github.com/qq1060656096/drugox/cmd/drugox@<新版本> new /tmp/ref --mod-path <本项目的模块路径> --name <本项目的名字> [和本项目相同的 --profile、--db、--cache、--queue、--commands]
diff -ru /tmp/ref/Makefile Makefile
diff -ru /tmp/ref/internal/infra internal/infra
```

不带 `--name` 时项目名取目录名 `ref`，应用名、库名都会不同，对比时满是无关的差别。用到的参数见项目的 `.drugox.yaml`；`--commands` 的列表在 `cmd/app/main.go` 的 `BuiltinCommands` 里。要看新版本生成的模块和旧模块有什么不同，在参照项目里用 `go tool drugox module new` 生成一个同名的模块再对比。只挑需要的改过来，不用整份覆盖。

**5. 框架带来的表结构（按需）。** 用数据库做消息队列后端的项目，队列的表是生成项目时从 `mqueue/database` 复制进 `migrations/queue/` 的迁移。新版本的表结构变了时，不改已经执行过的迁移，新增一个迁移补上差别：

```bash
go tool drugox migrate new mqueue <迁移名> --group queue --driver <数据库>
```

新的表结构在 `mqueue/database/schema/<数据库>.sql`（或者 `database.Schema("<数据库>")`），和项目里的迁移对比着写。

改了列名、主键这类变化，表里还没消费的消息不能直接带过去，按这个顺序做：停掉生产者（`serve` 和发消息的任务），等消费者把积压处理完（`queue consumer lag` 为 0），停掉消费者，执行新的迁移（删掉旧表、按新结构重建，或者改列名），再 `queue topic create --all`、`queue consumer create --all`，最后用新版本启动。

**同步图书示例的通知模块时。** 只更新框架依赖不会改动项目里的模块。已经生成的 `standard-queue`、`tenant-db` 要同步新版 `notice` 时，先把对应驱动的 `add_outbox_lease.notice` 迁移追加到项目的 `migrations/default/` 或 `migrations/tenant/`，序号接在本组最后。暂停旧版的还书和补发，执行 `migrate up` 给每个业务库的 `notice_outbox` 增加 `lease_until_ms`，再一起切换服务和补发任务。原有记录的租约初值为 0，未发出的事件可以继续补发。用 `notice outbox --status` 查看剩余条数，分馆项目加 `--tenant-id <馆>`。

**同步 SaaS 的密码实现时。** 新项目用带随机盐的 Argon2id 写入密码，仍能读取原有 bcrypt 记录，无需改表。已经生成的项目若要同步，先让所有登录实例都支持这两种格式，再切换注册和创建员工的写入逻辑。旧版程序无法校验新格式，一旦写入新密码，回滚时也要保留双格式校验。每次 Argon2id 计算需要 12 MiB 工作内存，启动前请按进程资源设置 `GOMEMLIMIT`，并为应用其他操作留出余量。

ARM64 上使用 Go 默认编译器的 SaaS 项目可以同步新生成项目中的 `internal/infra/iauth/password.go`、`password_arm64.go` 和 `password_test.go`。项目的最低 Go 版本为 1.27.1，用 `go get github.com/go-encryptions/argon2@v0.2.0` 和 `go mod tidy` 同步依赖。原有 Argon2id 参数和记录格式不变。用 `-tags purego` 构建可以切回 `golang.org/x/crypto/argon2`。其他架构继续使用原实现。

**同步并发配置时。** 新项目中 SQLite 的 `lending.max_concurrent_writes` 默认为 8。已有项目要采用这个上限，需同时修改配置。同步还书通知时，配套更新 `lending/event`、借阅服务和通知模块。普通钩子仍然适用，新增的 `PreparedHook` 可把事务内准备的事件和租约交给本次提交后的回调。回调只接收外层上下文，不能保留事务句柄。

SaaS 的 SQLite 项目可在全部实例更新后设置 `tenants.max_concurrent_registration_db: 2` 和 `oauth.max_concurrent_auth: 8`。前者限制注册时同时核验验证码和写入事务的总数，后者限制每个鉴权中间件同时核验的请求数。旧配置不加这两项时沿用原来的行为。

**同步企业微信机器人时。** 新建的 `bot.question` 主题默认使用 8 个分区，同一会话仍然顺序处理。已有主题不会自动改变。按机器资源和 CLI 配额决定是否扩容，变更分区前停收新消息并等原队列消费完毕，避免尚未处理的同一会话在两个分区上执行。

## 从 0.4.0 升级

v0.4.0 之后有几处不兼容的改动。用 v0.4.0 生成的项目换版本后，用到数据库的都编译不过，报错都是少了 `ctx` 参数：

```text
internal/infra/idbtest/idbtest.go:31:22: not enough arguments in call to mdb.New
	have (mdb.Config)
	want (context.Context, mdb.Config, ...mdb.Option)
```

### 改生成的代码

照上面的第 4 步用新版本生成一个参照项目，把下面的文件拷过来。自己改过这些文件时，对比着改：

| 项目 | 从 `/tmp/ref` 拷过来的文件 |
| --- | --- |
| 有数据库的项目 | `internal/infra/idbtest/` |
| `tenant-db` | 再加上 `internal/infra/idb/` |
| `saas` | 再加上 `internal/infra/idb/`、`internal/module/tenants/module.go`、`migrations/schema_test.go`、`cmd/app/routes_test.go` |

```bash
cp -R /tmp/ref/internal/infra/idbtest internal/infra/
```

`hello` 和没有数据库的项目不用改。

### 自己的代码

| 以前 | 现在 |
| --- | --- |
| `app.New(opts)` | `app.New(ctx, opts)` |
| `mdb.New(cfg, ...)` | `mdb.New(ctx, cfg, ...)` |
| `dbs.AddConn(...)`、`AcquireConn(...)`、`ResolveConn(...)` | 第一个参数加上 `ctx`，它取消时停止连接 |
| 自己写的 `mdb.Driver` 的 `Dialector(dsn)` | `Dialector(ctx, dsn)` |
| `Options.PrepareMigrations` 里自己 `AddConn`，返回 `error` | 返回连接配置 `(mdb.Config, error)`，由 `migrate` 命令打开 |
| `mmigrate` 的 `Status` 有一个库读不到就返回错误 | 接着读其他库，原因在这一项的 `Err` 里，要逐项检查 |
| `mmigrate.Create`、`PlanCreate` 的文件名用 UTC 日期 | 用传进来的 `now` 自己的时区，要 UTC 时传 `now.UTC()` |

`tb.Cleanup` 里的函数执行时，`t.Context()` 已经取消，那里要传 `context.Background()`。

### 配置和运行

- **时长要带单位。** `30` 以前当成 30 纳秒，现在报 `duration 30 has no unit`，改成 `30s`。`0` 不用带。
- **一次性命令的控制台日志写到标准错误。** `serve` 和 `queue consumer run` 以外的命令都是这样，配的是 `stdout` 也一样。crontab 里只收了标准输出的，改成 `>> job.log 2>&1`。
- **打开数据库最多等 10 秒。** 数据库不应答时启动失败，不再一直等。要等更久时设置连接的 `open_timeout`（秒）。
- **校验更严。** `tenant.base_domain` 只能是域名，不带协议、端口和通配符；URL 形式的 DSN 里，密码的特殊字符要转义。`config check` 会指出来。
- **请求超时返回 504。** 超过 `http.request_timeout` 的请求以前返回 500，按状态码告警的要跟着改。
- **`/readyz` 只查启动时打开的数据库连接。** 运行中按需打开的（如 `saas` 登记的业务库）断开时，不再把整个实例摘下来。
- **PostgreSQL 的查询写明列名**，不再用 `SELECT *`，模型里的列都要在表里。
- **GORM 自动写的时间用 UTC。** SQLite 把时间连同时区存成文本，以前按本地时区写的行和新写的行直接比较大小会不准，有按时间筛选的表要先把旧的行换成 UTC。

### 照新版本改 docker-compose.yml 时

新生成的 `docker-compose.yml` 在开头用 `name` 写明项目名。已有的项目加上它，数据卷的名字会跟着变，`make up` 启动的是空的数据库。要接着用原来的数据，先用 `docker compose ls` 查到现在的名字（一般是目录名），`name` 写成它。

`migrations/queue/` 里的文件名新版本是固定的，已经执行过的不要改名。要和新项目共用一个队列库时，见[多个应用共用一个后端](../../mqueue/README.md#多个应用共用一个后端)。

改完后做上面第 3 步的检查。

## 从 0.3 升级到 0.4

0.4 重做了 [mdb](../../mdb/README.md)：一个连接只连一个库，配置里不再有 `db_names`，也不再有带回调的 `Manager.Use`。用 0.3 生成的项目换版本后都编译不过，报错都在 `internal/infra/bizdb`：

```text
internal/infra/bizdb/db.go:89:16: db.WithContext undefined (type *mdb.Connection has no field or method WithContext)
internal/infra/bizdb/db.go:101:14: d.dbs.Use undefined (type *mdb.Manager has no field or method Use)
internal/infra/bizdb/tenant.go:97:22: dbs.Targets undefined (type *mdb.Manager has no field or method Targets)
```

生成的模块都通过 `bizdb.DB` 读写，只要改好这个包，模块的代码不用动。先备份数据库，照上面的第 1、2 步换好版本，再按下面的顺序改。这里以 v0.3.1 生成的项目为准。

### 改 internal/infra/bizdb

`Manager.Conn`、`Default`、`MustConn`、`MustDefault` 以前直接返回 `*gorm.DB`，现在返回 `*mdb.Connection`，要再调一次 `DB()`。`bizdb` 里改三处：

`db.go` 的 `Use`：

```go
func (d *DB) Use(ctx context.Context, fn func(tx *gorm.DB) error) error {
	if d.tenancy != TenantDBs {
		conn, err := d.dbs.Conn(Group, sharedConn)
		if err != nil {
			return fmt.Errorf("bizdb: %w", err)
		}
		return fn(conn.DB().WithContext(ctx))
	}
	id, err := TenantID(ctx)
	if err != nil {
		return err
	}
	conn, err := d.dbs.Conn(TenantGroup, prefix+id)
	if errors.Is(err, mdb.ErrConnNotFound) {
		return fmt.Errorf("%w %q: %w", ErrUnknownTenant, id, err)
	}
	if err != nil {
		return fmt.Errorf("bizdb: %w", err)
	}
	return fn(conn.DB().WithContext(ctx))
}
```

`tenant.go` 的 `Tenants`，开头到循环改成按连接名找租户，循环里面和后面不变：

```go
	conns, err := dbs.Conns(TenantGroup)
	if err != nil {
		return nil, fmt.Errorf("bizdb: %w", err)
	}
	var ids []string
	for _, name := range conns {
```

不是 SQLite 的项目，`bizdbtest/<数据库>.go` 里建库、删库的两处 `admin.MustConn("admin", "default").Exec(...)`，在 `Exec` 前加上 `DB()`：`admin.MustConn("admin", "default").DB().Exec(...)`。

自己的代码也用了 mdb 时，对照着改：

| 0.3 | 0.4 |
| --- | --- |
| `dbs.MustDefault().WithContext(ctx)` | `dbs.MustDefault().DB().WithContext(ctx)`，`Default`、`Conn`、`MustConn` 一样 |
| `dbs.Use(ctx, 分组, 库名, fn)` | 每个库一个连接，用 `dbs.Conn(分组, 连接名)` 取 |
| `dbs.Targets(分组)` | `dbs.Conns(分组)`，返回连接名 |
| `dbs.AddDatabase(分组, 连接名, 库名)` | `dbs.AddConn(ctx, 分组, 连接名, 配置)`，配置可以从同一个实例的连接用 `WithDatabase(库名)` 得到 |
| `dbs.TargetDSN(目标)` | `连接.WithDatabase(库名)`，返回的配置里有 `DSN` |

### 每个租户库一个连接

带租户库的项目（`--tenant-dbs`、`--example saas`），SQLite 以外的数据库都用 `db_names` 列出一个连接上的租户库，换版本后 `config check` 报错：

```text
错误：database.tenant.cluster_1: mconfig: has invalid keys: db_names
```

把 `config/config.yaml` 里的 `cluster_1` 换成每个租户一个连接，名字必须是 `tenant_<租户 ID>`：

```yaml
  tenant:
    tenant_a:
      driver: mysql
      dsn: "${DB_TENANT_A_DSN}"
      max_idle_conns: 5
      max_open_conns: 25
      conn_max_lifetime: 3600
      conn_max_idle_time: 600
    tenant_b:
      driver: mysql
      dsn: "${DB_TENANT_B_DSN}"
      max_idle_conns: 5
      max_open_conns: 25
      conn_max_lifetime: 3600
      conn_max_idle_time: 600
```

- DSN 直接指向这个租户的库：MySQL、SQL Server 写上库名，PostgreSQL 用 `search_path`，Oracle 用 `alterSession`。每种数据库的写法见用 `drugox new --profile tenant-db --db <数据库>` 生成的项目的 `.env.example`。
- 新的变量在 `.env` 和 `.env.example` 里都要加，`cmd/app` 的测试用 `.env.example` 检查配置。
- `max_open_conns` 以前是一个实例上所有租户共用的上限，现在每个租户一个池，要按租户数加起来算。
- 库和表不用动，执行过的迁移记在每个租户库里，改完后 `migrate status` 里没有待执行的。

以后加租户也是加一个连接，见[新租户的库](deploy.md#新租户的库)。

### 语言协商

请求头只认标准的 `Accept-Language`，不再看 `X-Language`；配置里写了 `lang.header`，或 `lang.negotiation` 里有 `header` 时启动报错，删掉即可。用 `X-Language` 选语言的客户端改成发 `Accept-Language`。

### 要用 module new 时：分组 business 改名为 default

0.4 的 `module new` 把模块放在 `default` 分组里，测试用 `internal/infra/idbtest`，这两样 0.3 生成的项目都没有。不改的话，项目原有的模块照常运行，但 `module new` 会报 `config/config.yaml 的 database.default 里没有连接`。以后还要生成模块的，在升级后第一次执行 `migrate up` 之前改好名：

1. 迁移目录改名。`module new` 只看 `migrations/default/` 里排到了几号，旧的迁移留在 `migrations/business/` 时，新迁移会从 `000001` 重新编号，和执行过的冲突。只有租户库模块的项目没有 `migrations/business/`，跳过这一步：

   ```bash
   git mv migrations/business migrations/default
   ```

2. `config/config.yaml` 的 `database.business` 改成 `database.default`，下面的连接不变。
3. `internal/infra/bizdb/doc.go` 的 `Group = "business"` 改成 `Group = "default"`，`bizdb_test.go` 的 `TestTenancy` 里两处 `"business"` 也改成 `"default"`。
4. 部署脚本里的 `--group business` 改成 `--group default`。
5. 用新版本、同样的数据库生成一个参照项目，把 `idbtest` 拷过来：

   ```bash
   go tool drugox new /tmp/ref --mod-path <本项目的模块路径> --name <本项目的名字> --db <本项目的数据库>
   cp -R /tmp/ref/internal/infra/idbtest internal/infra/
   go mod tidy
   ```

然后做下面的[检查](#检查)，通过后就能用 `go tool drugox module new <名字>` 生成模块了。新模块和原有的有两点不同：

- 不分租户，直接用 `mdb.Default` 读写，不经过 `bizdb`：`--with-tenant-rows`、`--with-tenant-dbs` 两个参数已经删掉。
- 不是 SQLite 的项目，新模块的测试读环境变量 `IDB_TEST_<数据库>_DSN`，原有模块的测试读 `BIZDB_TEST_<数据库>_DSN`，两个都要设，值一样；没设置时跳过用到数据库的测试。

#### 改名时走错了怎么恢复

记录表按分组名和序号记住执行过的迁移，所以目录、配置、`Group` 和记录里的分组名要一致。下面的 SQL 在这个分组的每个库上各执行一次，执行前先备份。

**忘了改目录。** `migrate up` 报 `version 000001 was applied as …, but the file is now …`，这个库上一个迁移都没执行。把旧的迁移移过去，新的迁移改成接在后面的序号，再执行 `migrate up`：

```bash
git mv migrations/business/* migrations/default/
rmdir migrations/business          # 空目录留着时编译不过
mv migrations/default/000001_<日期>_create_claims.claim.sqlite.sql migrations/default/000002_<日期>_create_claims.claim.sqlite.sql
```

**改名之前已经用新版本执行过 `migrate up`。** 记录搬到了 `business` 名下，改名后 `migrate status` 把旧的迁移都列为待执行，`migrate up` 报表已经存在。把记录也改名：

```sql
UPDATE mmigrate_applied SET group_name = 'default' WHERE group_name = 'business';
```

**两样都错了，新的迁移已经执行成功。** 记录表里 `business` 和 `default` 各有一个 `000001`。先照第一种移好文件、改好序号，再改记录：先把新迁移的记录改成新的序号（有多个时从最大的开始改），再改分组名，顺序反过来会主键冲突：

```sql
UPDATE mmigrate_applied SET version = 2 WHERE group_name = 'default' AND version = 1;
UPDATE mmigrate_applied SET group_name = 'default' WHERE group_name = 'business';
```

改完后 `migrate status` 里没有待执行的，或者只剩确实还没执行过的，再执行 `migrate up`。

### 检查

```bash
go vet ./...
go run ./cmd/app config check
go run ./cmd/app migrate up       # 第一次执行时把旧的迁移记录搬进新的记录表，已经执行过的不会再执行
make test
```

0.4 把迁移记录放在新的表 `mmigrate_applied` 里，按分组记；`migrate up` 的日志里有 `imported the records of mmigrate_history`，就是搬好了。旧的表留着不动。

业务库和队列库是同一个库的项目（`--db mysql --queue database` 默认就是这样），0.3 的记录不分组，后执行的分组会漏掉序号相同的迁移，它的表没有建出来。0.4 的第一次 `migrate up` 会补上；如果它报 `version 000001 was applied as …_create_mqueue_tables of module mqueue`，说明当时执行的是队列的迁移，把这条记录改回队列的分组再执行一次：

```sql
UPDATE mmigrate_applied SET group_name = 'queue' WHERE module = 'mqueue';
```

SQL Server 项目的 `bizdb_test.go` 里有 `CREATE TABLE IF NOT EXISTS`，SQL Server 不认，`TestShared` 和 `TestTenantDBs` 在 0.3 就通不过，和升级无关。

## 在 0.3 和 0.4 之间回退

0.3 把执行过的迁移记在 `mmigrate_history` 表里，0.4 换成了 `mmigrate_applied`。0.4 第一次执行 `migrate up` 时把旧表的记录搬一次，之后两张表各记各的，都不知道对方又执行了什么。所以换版本之前要先补齐记录，否则另一个版本执行过的迁移会再执行一遍：建表、加列会报错停下，`INSERT`、`UPDATE` 会悄悄改错数据。

下面的 SQL 在每个目标库上各执行一次，`business` 换成 `migrations/` 下的分组名。两个分组共用一个库时（如业务库和队列库），`mmigrate_history` 里只有按名字排在前面的那个分组的记录，只补这个分组。

**从 0.4 退回 0.3：**

1. 停掉部署流程里的 `migrate up`，把 `go.mod` 和相应的代码换回 0.3。已经执行过的迁移文件不要跟着退，留在 `migrations/` 里，新的迁移才不会重用它们的序号。
2. 把 0.4 期间执行过的迁移补进旧表：

   ```sql
   INSERT INTO mmigrate_history (version, module, name, applied_at)
   SELECT version, module, name, applied_at FROM mmigrate_applied
   WHERE group_name = 'business' AND version NOT IN (SELECT version FROM mmigrate_history);
   ```

3. 用 0.3 执行 `migrate status`，`PENDING` 里没有已经执行过的迁移，再执行 `migrate up`。

库里没有 `mmigrate_history` 时（项目第一次执行迁移用的就是 0.4，或者已经把它删了），0.3 会当成一个迁移都没执行过，不要这样退。

**退回 0.3 期间执行过迁移，再升级到 0.4：**

1. 换成 0.4 后先执行 `migrate status`。旧表里有新表没有的记录时，`PENDING` 写 `mismatch`，标准错误里列出是哪几个迁移；`migrate up` 报 `mmigrate_history has records missing from mmigrate_applied`，这个库一个迁移都不执行。v0.4.0 没有这个检查，会直接重跑，升级到它之前就要做第 2 步。
2. 把 0.3 期间执行过的迁移补进新表：

   ```sql
   INSERT INTO mmigrate_applied (group_name, version, module, name, applied_at)
   SELECT 'business', version, module, name, applied_at FROM mmigrate_history
   WHERE version NOT IN (SELECT version FROM mmigrate_applied WHERE group_name = 'business');
   ```

3. 再执行 `migrate status`，没有 `mismatch` 后执行 `migrate up`。还报同样的错误，说明退回期间有个新迁移用了 0.4 已经用掉的序号：把这个迁移文件改成分组里的下一个序号，在 `mmigrate_applied` 里按新序号补一条记录，再从 `mmigrate_history` 里删掉它的记录。

确定不再退回 0.3 后，可以删掉 `mmigrate_history`。

## 升级全局的 drugox

全局的 `drugox` 只用来创建新项目，新项目依赖它自己的版本：

```bash
go install github.com/qq1060656096/drugox/cmd/drugox@latest
drugox version
```

创建项目时要依赖别的版本，用 `drugox new --drugox-version <版本>`。已有的项目不受全局命令影响，在项目里一直用 `go tool drugox`。
