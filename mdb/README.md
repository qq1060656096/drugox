# mdb

`mdb` 包基于 [gorm](https://gorm.io) 按"分组 → 连接"管理数据库连接池：每个连接一个连接池；同一个数据库实例上的多个租户库可以共用一个连接池，用 `Use` 在回调期间切到某个租户库。

```go
import "github.com/qq1060656096/drugox/mdb"
```

取到的连接池就是 `*gorm.DB`，业务代码照常用 gorm。驱动照 `database/sql` 的方式注册：本包不导入任何驱动，由应用空导入需要的驱动包。内置五个驱动：

| 驱动 | 包 | gorm 驱动 | `Use` 切换的是 | cgo |
| --- | --- | --- | --- | --- |
| `mysql` | `mdb/mysql` | `gorm.io/driver/mysql` | 库（`USE`） | 不需要 |
| `postgres` | `mdb/postgres` | `gorm.io/driver/postgres`（pgx） | schema（`search_path`） | 不需要 |
| `sqlserver` | `mdb/sqlserver` | `gorm.io/driver/sqlserver` | 库（`USE`） | 不需要 |
| `oracle` | `mdb/oracle` | `github.com/oracle-samples/gorm-oracle`（godror） | schema（`CURRENT_SCHEMA`） | 需要，还要装 Oracle Instant Client |
| `sqlite` | `mdb/sqlite` | `gorm.io/driver/sqlite`（go-sqlite3） | 不支持，只能当单库用 | 需要 |

下文说的"库"指 `Use` 能在一个连接上切换到的东西：MySQL、SQL Server 是库，PostgreSQL、Oracle 是 schema。各驱动的细节见[驱动](#驱动)。

## 特点

- **约定 `default` 分组的 `default` 连接**：单库用 `database.default.default`，其他分组和连接由使用者按需添加（如多租户的 `business`）；找不到时直接报错，不会回落到别的分组。
- **多租户共用连接池**：一个数据库实例上的所有租户库共用一个连接池，`Use` 借一个固定连接，先切到目标库再调用回调，结束后归还。
- **换数据库只改配置**：MySQL、PostgreSQL、SQL Server、Oracle、SQLite 用同一套 API，切库语句由驱动生成。
- **只能切到白名单里的库**：`Use` 只接受配置的 `db_names` 和运行时 `AddDatabase` 登记的库，其他库名直接报错，不会拼进 SQL。
- **不串库**：每次借出连接都重新切库，不因为连接"已经在这个库"而跳过；回调里先写后读、开事务都留在固定连接上。
- **误嵌套立即报错**：回调里用回调的 ctx 再调用 `Use` 时立即返回 `ErrNestedUse`，而不是在连接池上互相等到超时。
- **迁移有目标库列表**：`Targets` 列出一个分组要处理的所有库，`TargetDSN` 给出直接连到每个库的 DSN。
- **配置错误一次报全**：所有配置错误用 `errors.Join` 一次返回，每条都带配置路径。

## 快速开始

`config.yaml`：

```yaml
database:
  default:                        # 分组名
    default:                      # 连接名
      driver: mysql
      dsn: "${DB_DEFAULT_DSN}"    # 带库名
      max_idle_conns: 10
      max_open_conns: 100
      conn_max_lifetime: 3600     # 秒
  business:
    cluster_1:                    # 一个 MySQL 实例
      driver: mysql
      dsn: "${DB_CLUSTER1_DSN}"   # 不带库名
      max_idle_conns: 100
      max_open_conns: 100
      conn_max_lifetime: 3600
      db_names: [tenant_1, tenant_2, tenant_3]
```

`.env`：

```dotenv
DB_DEFAULT_DSN=root:secret@tcp(127.0.0.1:3306)/shop?parseTime=true
DB_CLUSTER1_DSN=root:secret@tcp(10.0.0.1:3306)/?parseTime=true
```

代码：

```go
import (
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // 空导入即注册驱动
	"github.com/qq1060656096/drugox/mlog"
)

func newDB(src *mconfig.Source, l *mlog.Logger) (*mdb.Manager, error) {
	var cfg mdb.Config
	if err := src.Decode("database", &cfg); err != nil {
		return nil, err
	}
	return mdb.New(cfg, mdb.WithLogger(l.Channel("database"))) // New 会先校验配置
}
```

使用：

```go
m, err := newDB(src, logger)
if err != nil {
	return err
}
defer m.Close()

// 单库：直接用连接池
db := m.MustDefault() // 即 default 分组的 default 连接；启动装配阶段取一次，之后复用
var u User
err = db.WithContext(ctx).First(&u, id).Error

// 多租户：在回调期间切到租户库，回调里只用 tx
ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
defer cancel()
err = m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
	return tx.Create(&order).Error
})
```

`Manager` 可以并发使用。

## 配置

```go
type Config map[string]map[string]ConnConfig // 分组名 → 连接名 → 连接配置

type ConnConfig struct {
	Driver          string   `mapstructure:"driver"`
	DSN             string   `mapstructure:"dsn"`
	MaxIdleConns    int      `mapstructure:"max_idle_conns"`
	MaxOpenConns    int      `mapstructure:"max_open_conns"`
	ConnMaxLifetime int      `mapstructure:"conn_max_lifetime"`
	ConnMaxIdleTime int      `mapstructure:"conn_max_idle_time"`
	DBNames         []string `mapstructure:"db_names"`
}
```

| 字段 | 说明 |
| --- | --- |
| `<分组名>`、`<连接名>` | 只能是小写字母、数字、下划线，名字由使用者决定 |
| `driver` | 必填，驱动名，必须已经注册（即空导入了驱动包） |
| `dsn` | 必填，连接串，格式由驱动决定。配了 `db_names` 时通常不带库名 |
| `max_idle_conns` | 最大空闲连接数；0 或不写用 `database/sql` 的默认值 2 |
| `max_open_conns` | 最大打开连接数，是整个连接池的上限；0 或不写表示不限制，见 [max_open_conns](#max_open_conns) |
| `conn_max_lifetime` | 连接最大生命周期，单位秒；0 或不写表示不限制 |
| `conn_max_idle_time` | 连接最大空闲时间，单位秒；0 或不写表示不限制 |
| `db_names` | 这个连接上可以用 `Use` 切换到的库（PostgreSQL、Oracle 写 schema 名），见[多租户](#多租户)；sqlite 连接不能配 |

- 库名只能是字母、数字、下划线，最长 64，驱动还可以有自己的限制（如 PostgreSQL 最长 63 字节）。同一分组内一个库名只能出现一次（不管在哪个连接上），这样 `Use` 只凭分组名和库名就能找到连接；不同分组可以有同名库。
- 数值不能为负。只设置大于 0 的参数，0 保持 `database/sql` 的默认值。
- 底层的 viper 会把 key 转成小写，配置文件里的分组名、连接名写成大写也会变成小写；`db_names` 里的库名是值，保持原样。

`Config.Validate` 校验名字、`driver`、`dsn`、数值和库名，所有错误一次返回，每条错误都带配置路径：

```text
database.Default: mdb: invalid name
database.Default.default.driver: mdb: unknown driver "postgres"
database.business.cluster_2.dsn: required
database.business.cluster_2.db_names[0]: mdb: duplicate database "tenant_1" (already in cluster_1)
database.business.pg_1.db_names[0]: mdb: invalid name "...": postgres: schema name longer than 63 bytes
database.local.default.db_names: mdb: use not supported by driver "sqlite"
```

上面第二行的 `postgres` 驱动没有注册，是因为没有空导入 `mdb/postgres`。

`New` 会先调用 `Validate`；`Config` 实现了 `mconfig.Validator`，也可以和其他组件的配置一起用 `mconfig.Validate` 校验，一次报出所有组件的错误。

校验通过后，`New` 按分组名、连接名的顺序为每个连接打开连接池。打开时 gorm 会 ping 一次数据库，所以数据库连不上时 `New` 就会报错，如 `mdb: open default.default: dial tcp 127.0.0.1:3306: connect: connection refused`。某个连接打开失败时，`New` 会关闭已经打开的连接池再返回。

## 单库

DSN 带库名的连接直接用 `Conn` 取连接池。约定单库用 default 分组的 default 连接，`Default`、`MustDefault` 是它的简写：

```go
db, err := m.Conn("default", "default") // 和 m.Default() 相同
if errors.Is(err, mdb.ErrConnNotFound) {
	// default 分组里没有 default 这个连接
}

db = m.MustDefault() // 和 m.MustConn("default", "default") 相同，出错时 panic，只在启动装配阶段使用
```

- 同一个连接每次返回同一个 `*gorm.DB`，在启动装配阶段取一次，之后复用。
- `Groups()` 返回所有分组名，`Conns(group)` 返回一个分组的所有连接名，都排好序。
- `Ping(ctx)` 逐个 ping 所有连接池，可以用在健康检查里；所有错误一次返回，如 `mdb: ping default.default: ...`。
- `Close()` 按打开的相反顺序关闭所有连接池，多次调用安全。

## 多租户

一个数据库实例上的所有租户库共用一个连接池（DSN 不带库名），`db_names` 列出这个实例上的库。`Use` 从连接池借一个固定连接，先执行驱动生成的切库语句（MySQL 是 `` USE `库名` ``，各驱动见[驱动](#驱动)），再在这个连接上调用回调，结束后归还：

```go
ctx, cancel := context.WithTimeout(ctx, 5*time.Second) // 一定要带截止时间
defer cancel()

err := m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
	return tx.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		return tx.Model(&Stock{}).Where("id = ?", order.StockID).
			Update("qty", gorm.Expr("qty - ?", order.Qty)).Error
	})
})
```

| 情况 | 结果 |
| --- | --- |
| 分组不存在 | 返回 `ErrGroupNotFound`，不借连接 |
| 库不在这个分组的白名单里 | 返回 `ErrDatabaseNotFound`，不借连接、不切库 |
| 借不到连接（ctx 结束、连接池已关闭） | 原样返回 `database/sql` 的错误，如 `context.DeadlineExceeded`、`sql: database is closed`，不调用回调 |
| 切库失败（比如库已经被删掉） | 返回 `mdb: use business.tenant_1: ...`，不调用回调 |
| 回调返回错误 | 原样返回，不包装 |
| 回调 panic | 连接照样归还，panic 继续向上抛 |
| ctx 来自一次进行中的 `Use` 的回调 | 返回 `ErrNestedUse`，见[不要嵌套 Use](#不要嵌套-use) |

- 每次借出都先切库，不会因为连接"已经在这个库"而跳过：连接的当前库由上一个使用者决定。
- 切库语句由驱动生成并转义库名；白名单外的库名根本不会拼进 SQL。
- 交给回调的 `tx` 是固定连接上的新会话，先写后读、开事务都留在这个连接上。
- ctx 控制借连接和回调里的每条语句。连接池满时 `Use` 会排队等连接，直到 ctx 结束。

租户 ID 到库名的映射由应用决定，本包不处理。比如用 `mtenant` 包识别出的租户 ID 拼出库名（租户 ID 允许 `-`、`.`、`@` 等，库名不允许，要自己检查、转换或查表）：

```go
id, err := mtenant.ID(ctx) // 没有租户时 mtenant.ErrNotFound
if err != nil {
	return err
}
err = m.Use(ctx, "business", tenantDB(id), fn) // tenantDB 由应用实现
```

需要在回调外使用固定连接，可以调用 `db, release, err := m.Borrow(ctx, target)`。成功后立即 `defer release()`，归还前关闭查询结果、结束事务。`target` 可以从 `Targets` 取得。按库名切库时也可以直接传 `mdb.Target{Group: "business", Database: "tenant_1"}`，同样检查白名单。只指定 `Conn` 的用法限于没有登记库名的连接。

### 登记新库

新租户开通后用 `AddDatabase` 把它的库登记到某个连接上，之后就可以 `Use`：

```go
err := m.AddDatabase("business", "cluster_1", "tenant_4")
```

- 只登记库名，不建库，也不检查库是否存在；库不存在时 `Use` 在切库这一步失败。
- 驱动不支持切库（sqlite）时返回 `ErrUseNotSupported`；驱动不接受这个库名（如 PostgreSQL 超过 63 字节）时返回 `ErrInvalidName`。
- 连接必须存在；库名规则同 `db_names`；同一分组内库名已经登记过（配置里的或运行时登记的，不管在哪个连接上）时返回 `ErrDuplicateDatabase`，如 `mdb: duplicate database "tenant_1": already in business.cluster_1`。
- 可以并发调用，和 `Use` 同时进行也安全。
- 只改当前进程的内存：进程重启或者有多个实例时，每个进程都要自己登记。通常在启动时从租户表读出所有库名逐个登记，开通新租户时再通知各个实例。

### 回调里的规矩

`Use` 期间回调独占一个连接，并且这个连接停在目标库上。回调里：

- **只用参数 `tx` 执行语句**。用外层的 `*gorm.DB`（如 `Conn` 的返回值）会去连接池拿任意一个连接，它可能停在别的租户库上。
- 可以正常使用 `tx.Transaction(...)`，事务就在这个固定连接上。
- 不要在 `tx` 上开 `tx.Session(&gorm.Session{PrepareStmt: true})`，它会离开固定连接。全局开启 `gorm.Config{PrepareStmt: true}`（用 `WithGormConfig`）没有问题。
- 不要把 `tx` 带出回调，包括交给回调返回后还在运行的 goroutine：回调返回后再用会报 `sql.ErrConnDone`。
- 不要做慢操作（HTTP 调用、长时间计算等）：连接被占着，别的请求只能排队。
- 不要修改会话状态：`SET` 会话变量、用户变量、临时表、`LOCK TABLES` 等会留在连接上，带给下一个借到这个连接的使用者。下次借出时只会重新切库，不会重置其他会话状态（SQL Server 例外，见[直接用连接池的风险](#直接用连接池的风险)）。
- 不要再调用 `Use`，见下一节。

### 不要嵌套 Use

回调里再 `Use`（不管是另一个库还是同一个库）会再借一个连接：每层多占一个连接，连接池小或并发高时所有请求互相等待，卡到 ctx 超时；ctx 没有截止时间就会永久卡住。需要访问两个库时，先后调用两次：

```go
err := m.Use(ctx, "business", a, func(tx *gorm.DB) error { ... })
if err != nil {
	return err
}
err = m.Use(ctx, "business", b, func(tx *gorm.DB) error { ... })
```

`Use` 会在交给回调的 `tx` 的 ctx（`tx.Statement.Context`）里做标记，嵌套的 `Use` 收到带标记的 ctx（包括从它派生的 ctx、回调里事务的 ctx）时立即返回 `ErrNestedUse`。所以回调里往下传 ctx 时用 `tx.Statement.Context`，误嵌套能马上暴露：

```go
err := m.Use(ctx, "business", "tenant_1", func(tx *gorm.DB) error {
	return svc.Do(tx.Statement.Context, tx) // svc 里如果再 Use，立即返回 ErrNestedUse
})
```

这个检测只能发现 ctx 来自回调的情况：回调里直接用外层的 ctx 调用 `Use` 发现不了，仍然会多占一个连接。所以调用方要传带截止时间的 ctx。`Use` 返回后标记失效，回调里保存下来的 ctx 之后可以正常使用。

### 直接用连接池的风险

配了 `db_names` 的连接，`Conn` 照样可以取到连接池，用不用 `Use` 由使用者决定。但切库是会话状态，连接归还后不会自动恢复：直接在这个连接池上执行不带库名的 SQL，可能读写到任意一个租户库，结果取决于这个连接上一次被谁用过。开发环境只有一两个连接时可能"碰巧正确"，上线后才串库。

| 驱动 | `Use` 之后直接用连接池 |
| --- | --- |
| `mysql` | 停在上一次 `USE` 的库上；连接没用过时报 `1046 No database selected` |
| `postgres` | `search_path` 停在上一次的 schema 上 |
| `sqlserver` | go-mssqldb 复用连接时会重置会话，回到登录账号的默认库（DSN 里的 `database`） |
| `oracle` | 没有在真实数据库上验证；`CURRENT_SCHEMA` 是会话状态，预计和 PostgreSQL 一样停在上一次的 schema 上 |

直接用这种连接池只适合和库无关的语句，比如健康检查的 `SELECT 1`。

### max_open_conns

- 同一个实例的所有租户库共用一个连接池，`max_open_conns` 是整个实例的上限，不是每个库的上限。
- 显式配置为大于 0 的值。0 表示不限制，嵌套 `Use` 或慢回调会一直新建连接，直到撞上数据库的最大连接数（如 MySQL 的 `max_connections`）。`Use` 期间一个连接被独占，按"并发 `Use` 数 × 回调持有时间"估算。
- 正确使用（不嵌套）时，`max_open_conns: 1` 也不会卡死、不会串库，只是排队。
- `max_idle_conns` 建议接近 `max_open_conns`，否则高并发下归还的连接会被关掉再重建。

### 验证范围

切库方案用集成测试（切库、事务、先写后读、嵌套检测，以及 1 个、2 个连接的连接池上 500 次随机切库不串库）在下面这些组合上验证过：

| 驱动 | 验证过的版本 |
| --- | --- |
| `mysql` | MySQL 9.7 + go-sql-driver/mysql v1.11.0 |
| `postgres` | PostgreSQL 18 + pgx v5.10.0 |
| `sqlserver` | SQL Server 2022 + go-mssqldb v1.9.6 |
| `oracle` | Oracle Free（镜像 `gvenzl/oracle-free:23`）+ gorm-oracle v1.1.3、godror v0.51.0 |

MariaDB、其他版本，以及 ProxySQL、PgBouncer 等会复用或多路复用后端连接的中间件下没有验证。PgBouncer 的 transaction、statement 池模式不保留会话状态，`Use` 设的 `search_path` 会丢，不能用。

## 迁移

按分组执行项目的 SQL 迁移文件用 [mmigrate](../mmigrate/README.md)：它用 `Targets` 列出目标库，在 `Use`（没有登记库的连接用 `Conn`）借出的固定连接上执行。

自己写迁移时，也可以不经过 `Use`，给每个目标库单独建连接。`Targets` 返回一个分组里要处理的目标库，`TargetDSN` 返回直接连到目标库的 DSN：

```go
targets, err := m.Targets("business")
if err != nil {
	return err
}
for _, t := range targets {
	dsn, err := m.TargetDSN(t)
	if err != nil {
		return err
	}
	if err := migrate(dsn); err != nil {
		return fmt.Errorf("migrate %s.%s.%s: %w", t.Group, t.Conn, t.Database, err)
	}
}
```

`migrate` 由应用实现，比如用 gorm 的 `AutoMigrate`：

```go
import gormmysql "gorm.io/driver/mysql"

func migrate(dsn string) error {
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	return db.AutoMigrate(&Order{}, &Stock{})
}
```

```go
type Target struct {
	Group    string // 分组名
	Conn     string // 连接名
	Database string // 库名，为空表示用连接 DSN 自带的库
}
```

- 登记了库（`db_names` 或 `AddDatabase`）的连接，每个库一个目标；没有登记库的连接一个目标，`Database` 为空。
- 按连接名、库名排序。运行时 `AddDatabase` 登记的库也在里面。
- `TargetDSN`：`Database` 为空时返回连接的原 DSN；否则用驱动换成目标库，其他参数不变。`Database` 必须登记在 `Conn` 这个连接上，否则返回 `ErrDatabaseNotFound`。

## 日志和 gorm 配置

```go
m, err := mdb.New(cfg,
	mdb.WithLogger(logger.Channel("database")),
	mdb.WithGormConfig(func(c *gorm.Config) {
		c.PrepareStmt = true
		c.SkipDefaultTransaction = true
	}),
)
```

| 选项 | 说明 |
| --- | --- |
| `WithLogger(l)` | gorm 的日志写到 `l`（`*slog.Logger`，如 `mlog.Logger.Channel` 的返回值）：只记录 warn 及以上和超过 200ms 的慢查询，忽略 `ErrRecordNotFound`。不设置或为 nil 时用 `slog.Default()` |
| `WithGormConfig(fn)` | 打开每个连接前修改它的 `*gorm.Config`。每个连接都有自己的配置，`fn` 对每个连接各调用一次；调用时 `Logger` 已经设置好，`fn` 可以覆盖它。多次使用时按顺序调用，nil 忽略 |

SQL 日志带着语句所在的位置，几个库结构一样时靠它分清是哪个库出错、变慢：

| 字段 | 值 |
| --- | --- |
| `group` | 分组名 |
| `connection` | 连接名 |
| `database` | 库名。只有 `Use` 里的语句（含切库语句）有；直接用连接池时不知道停在哪个库，不带 |

用 `WithGormConfig` 换掉了 `Logger`（包括 `c.Logger = c.Logger.LogMode(...)` 这样只改级别）的连接，`Use` 里不再加 `database`。

## 驱动

空导入要用的驱动包，配置里的 `driver` 写驱动名。每个驱动包都导出 `Name`（注册的名字）和实现了 `mdb.Driver` 的 `Driver`。

### mysql

```go
import _ "github.com/qq1060656096/drugox/mdb/mysql"
```

- DSN 是 [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql#dsn-data-source-name) 的格式，如 `root:secret@tcp(127.0.0.1:3306)/shop?parseTime=true`。模型里有 `time.Time` 字段时加上 `parseTime=true`。
- 切库语句是 `` USE `库名` ``，库名里的反引号写成两个。
- `TargetDSN` 解析 DSN 后只换库名，其他参数（`parseTime` 等）保持不变。

### postgres

```go
import _ "github.com/qq1060656096/drugox/mdb/postgres"
```

PostgreSQL 不能在一个连接上换库，所以每个租户是同一个库里的一个 schema，`db_names` 写 schema 名：

```yaml
database:
  business:
    pg_1:
      driver: postgres
      dsn: "postgres://app:${PG_PASSWORD}@10.0.0.2:5432/saas?sslmode=disable" # 连到放租户 schema 的那个库
      max_open_conns: 50
      db_names: [tenant_1, tenant_2]
```

- DSN 是 pgx 的格式，URL（`postgres://...`）或 keyword/value（`host=... dbname=...`）都可以。
- 切库语句是 `SELECT set_config('search_path', '"tenant_1"'::regnamespace::text, false)`：把 `search_path` 设成这一个 schema。用 `regnamespace` 转换是为了在 schema 不存在时报错（`SET search_path` 指向不存在的 schema 不会报错）。
- `search_path` 里只有租户 schema，不带 `public`：租户 schema 里没有的表直接报 `relation does not exist`，不会读到 `public` 里的同名表。要用 `public` 里的表或函数时写全名，如 `public.plans`。
- schema 名原样使用（加双引号，区分大小写）。PostgreSQL 里不加引号建的 schema 是小写，`db_names` 也写小写；schema 名最长 63 字节，`Validate` 会检查。
- `TargetDSN` 在 DSN 上加 `search_path` 参数，连上之后当前 schema 就是目标 schema，`AutoMigrate` 会把表建在里面。DSN 解析不了，或者加上的参数会被 DSN 的结尾吞掉（比如以 `password=` 这样没有引号的空值结尾）时返回错误，不会悄悄连到别的 schema。
- pgx 会按连接缓存预处理语句。各租户 schema 的表结构不一致时（比如迁移到一半），同一条 SQL 换了 schema 之后结果列变了，PostgreSQL 会报 `cached plan must not change result type`。迁移期间尽量让所有租户 schema 一起变，或者在 DSN 上加 `default_query_exec_mode=exec` 关掉语句缓存。

### sqlserver

```go
import _ "github.com/qq1060656096/drugox/mdb/sqlserver"
```

- DSN 是 [go-mssqldb](https://github.com/microsoft/go-mssqldb#connection-parameters-and-dsn) 的格式，URL（`sqlserver://sa:secret@10.0.0.3:1433?encrypt=disable`）、ADO（`server=...;user id=...`）、ODBC（`odbc:server=...`）都可以。多租户连接的 DSN 不写 `database`，登录后在账号的默认库上。
- 切库语句是 `USE [库名]`，库名里的 `]` 写成两个；库名最长 128 个字符。
- `TargetDSN` 设置 DSN 的 `database` 参数，其他参数保持不变。DSN 里有没闭合的引号、设置的库名没有生效时返回错误，不会悄悄连到别的库。
- go-mssqldb 复用连接时会重置会话（`sp_reset_connection`），归还后的连接回到默认库，不会停在租户库上。
- 插入时按 `clause.OnConflict` 的 `Columns` 判断冲突，和其他数据库一样；`gorm.io/driver/sqlserver` 自己只按主键判断，撞上别的唯一索引时返回错误。要写上 `Columns`：不写时还是只看主键。一次插入多行时，不把自增 ID 写回结构体。

### oracle

```go
import _ "github.com/qq1060656096/drugox/mdb/oracle"
```

Oracle 也是每个租户一个 schema（即一个用户），`db_names` 写 schema 名：

```yaml
database:
  business:
    ora_1:
      driver: oracle
      dsn: 'user="app" password="${ORA_PASSWORD}" connectString="10.0.0.4:1521/ORCLPDB1"'
      max_open_conns: 50
      db_names: [tenant_1, tenant_2]   # 对应 schema TENANT_1、TENANT_2
```

- 用的是 gorm 文档推荐的 [gorm-oracle](https://github.com/oracle-samples/gorm-oracle)，底层是 [godror](https://github.com/godror/godror)：**需要 cgo**（`CGO_ENABLED=0` 时编译不了），运行的机器上要装 [Oracle Instant Client](https://www.oracle.com/database/technologies/instant-client.html)。macOS 上在 DSN 里用 `libDir="..."` 指定 Instant Client 的目录。
- DSN 是 godror 的格式，如 `user="app" password="..." connectString="host:1521/service"`，也可以写 `oracle://app:secret@host:1521/service`。
- 切库语句是 `ALTER SESSION SET CURRENT_SCHEMA = "TENANT_1"`。schema 名按 Oracle 对不加引号的标识符的规则转成大写，所以 `db_names` 里写 `tenant_1` 对应用户 `TENANT_1`；名字不能含双引号，最长 128 字节。
- 只换当前 schema，不换登录用户：权限仍然是 DSN 里那个用户的，它要有访问各租户 schema 里的表的权限（如 `SELECT ANY TABLE`，或者逐个授权）。
- `TargetDSN` 在 DSN 上加 `alterSession="CURRENT_SCHEMA=..."`，godror 连上时设置当前 schema；DSN 里原有的 `CURRENT_SCHEMA` 设置被替换。
- 表名、列名不加双引号（gorm-oracle 的 `SkipQuoteIdentifiers`），Oracle 按大写匹配，和其他数据库一样不区分大小写：建表时名字不加引号，gorm 的模型和 `Where("status = ?")` 这样手写的条件、SQL 在各种数据库上写法相同。名字不能是 Oracle 的保留字（如 `level`、`size`、`comment`、`date`、`user`）。
- godror 默认每个连接单独建会话（`standaloneConnection=1`），和其他驱动一样。如果在 DSN 里打开 OCI 会话池（`standaloneConnection=0`），用户名、connectString 相同的所有连接池共用会话，`Use` 设的 `CURRENT_SCHEMA` 可能带到另一个连接池，多租户连接不要这样配。
- 几个事务同时插入同一个值时，gorm-oracle 会返回 `ORA-00001`，`clause.OnConflict` 写了 `DoNothing` 也一样。本驱动遇到它时把同一条插入再执行一次，结果和其他数据库相同：已经有就什么都不做。

### sqlite

```go
import _ "github.com/qq1060656096/drugox/mdb/sqlite"
```

```yaml
database:
  local:
    default:
      driver: sqlite
      dsn: "runtime/app.db?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
      max_open_conns: 4
```

- SQLite 一个文件就是一个库，不能切换：sqlite 连接配了 `db_names` 时 `Validate` 报错，`AddDatabase` 返回 `ErrUseNotSupported`，只能用 `Conn` 当单库用。
- 底层是 gorm 官方的 `gorm.io/driver/sqlite`（[go-sqlite3](https://github.com/mattn/go-sqlite3)），**需要 cgo**：`CGO_ENABLED=0` 时能编译，但打开连接会失败。
- DSN 是文件路径，可以带 go-sqlite3 的参数。多个连接同时写时建议开 WAL 和 `_busy_timeout`，否则容易报 `database is locked`。
- 有先查后写的事务（如先查有没有重名再插入）、又有不止一个连接或进程写同一个文件时，再加 `_txlock=immediate`：事务一开始就拿写锁，拿不到时按 `_busy_timeout` 等。不加时事务读完再写，这中间别的连接提交过的话，SQLite 不等待、直接返回 `database is locked`，`_busy_timeout` 也不管用。代价是只读的事务也要排队拿写锁；不在事务里的查询不受影响。
- `:memory:` 每个连接各是一个独立的空库，连接池里有多个连接时数据会"时有时无"；要用内存库时写 `file::memory:?cache=shared`，或者 `max_open_conns: 1`。
- 目录不存在时 `New` 报错，go-sqlite3 只建文件不建目录。错误里带目录和文件路径，如 `mdb: open local.default: sqlite: directory "runtime" of database file "runtime/app.db" does not exist`；把程序和配置复制到新目录运行时，先建好 `runtime/`。

## 编写驱动

驱动实现 `Driver`，在驱动包的 `init()` 里用 `Register` 注册：

```go
type Driver interface {
	// Dialector 根据 dsn 创建 gorm 的 Dialector，New 用它打开连接池
	Dialector(dsn string) gorm.Dialector
	// DSNWithDatabase 返回直接连到库 database 的 DSN，TargetDSN 用它
	DSNWithDatabase(dsn, database string) (string, error)
	// UseStatement 返回切换到 database 的语句，必须负责转义库名；库不存在时这条语句要执行失败
	UseStatement(database string) (string, error)
}
```

```go
package mydriver

import "github.com/qq1060656096/drugox/mdb"

func init() {
	mdb.Register("mydriver", Driver{})
}
```

- 应用空导入驱动包后，配置里就可以写 `driver: mydriver`。
- 库名虽然已经过白名单和字符校验，`UseStatement` 仍然要自己转义，不要依赖调用方。
- 库不存在时切库语句要报错，`Use` 才能在调用回调之前发现。PostgreSQL 的 `SET search_path` 就不报错，所以 postgres 驱动改用 `regnamespace` 转换。
- `Validate` 和 `AddDatabase` 也会调用 `UseStatement` 检查库名：返回 `ErrUseNotSupported`（可以包装）表示驱动不支持切库，这个驱动的连接就不能配 `db_names`；返回其他错误表示驱动不接受这个库名，会包装成 `ErrInvalidName`。所以 `UseStatement` 不能有副作用。
- 不支持切库的驱动，`DSNWithDatabase` 也返回 `ErrUseNotSupported`；`TargetDSN` 不会对这种连接调用它。
- 名字重复或驱动为 nil 时 `Register` 会 panic，同 `database/sql.Register`。`Drivers()` 返回已注册的驱动名。
- 驱动的集成测试可以直接用 `internal/mdbtest` 里的共用套件，见[测试](#测试)。

## 不做的事

| 不做 | 原因和替代办法 |
| --- | --- |
| 读写分离（从库） | 暂不支持；以后在连接下面加 `replicas`（从库列表），分组和连接这两层不变 |
| 找不到分组时回落到 `default` 或别的分组 | 回落会把业务库的读写悄悄打到别的库上；找不到时直接报错 |
| 建库、检查库是否存在 | `AddDatabase` 只登记库名；建库由开通租户的流程负责 |
| 租户 ID 到库名的映射 | 由应用决定，见[多租户](#多租户) |
| 归还连接时重置会话状态 | 只保证下次借出时重新切库；回调里不要改会话状态，见[回调里的规矩](#回调里的规矩) |

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `ErrGroupNotFound` | 分组不存在（`Conn`、`Default`、`Conns`、`Use`、`AddDatabase`、`Targets`、`TargetDSN`） |
| `ErrConnNotFound` | 分组里没有这个连接（`Conn`、`Default`、`AddDatabase`、`TargetDSN`） |
| `ErrDatabaseNotFound` | 库不在分组的白名单里（`Use`），或没有登记在指定的连接上（`TargetDSN`） |
| `ErrDuplicateDatabase` | 同一分组里同一个库名登记了两次（`Validate`、`AddDatabase`） |
| `ErrInvalidName` | 分组名、连接名或库名不合法，或驱动不接受这个库名（`Validate`、`AddDatabase`） |
| `ErrUnknownDriver` | 连接的驱动没有注册，通常是忘了空导入驱动包 |
| `ErrNestedUse` | 在 `Use` 的回调里用回调的 ctx 又调用了 `Use` |
| `ErrUseNotSupported` | 驱动不支持切库（sqlite）的连接配了 `db_names`（`Validate`），或对它 `AddDatabase` |

都可能被包装后返回，用 `errors.Is` 判断：

```go
err := m.Use(ctx, "business", db, fn)
if errors.Is(err, mdb.ErrDatabaseNotFound) {
	// 库没有登记：配置里漏了，或者新租户还没 AddDatabase
}
```

本包自己产生的其他错误都以 `mdb:` 开头并带上连接路径，如 `mdb: open default.default: ...`、`mdb: use business.tenant_1: ...`、`mdb: ping business.cluster_1: ...`。`Use` 回调返回的错误、`Use` 借连接时 `database/sql` 的错误原样返回；用 `*gorm.DB` 执行语句的错误是 gorm 和驱动自己的。

先看 `Error` 再看 `RowsAffected`：出错时 `RowsAffected` 不是写进库的条数。如 `CreateInBatches` 有多批时在一个事务里执行，某一批失败时整个回滚、一条也没写进去，`RowsAffected` 却是失败之前几批的条数之和；关了默认事务（`SkipDefaultTransaction`）时失败之前的几批已经写进去了。要知道库里实际有多少条时重新查询：

```go
res := db.WithContext(ctx).CreateInBatches(items, 100)
if res.Error != nil {
	return res.Error // 不要用 res.RowsAffected 当作写进去的条数
}
```

## API 一览

| 名称 | 说明 |
| --- | --- |
| `New(cfg, opts...) (*Manager, error)` | 校验配置，按分组名、连接名的顺序为每个连接打开连接池 |
| `WithLogger(l)`、`WithGormConfig(fn)` | `New` 的选项，见[日志和 gorm 配置](#日志和-gorm-配置) |
| `(Config).Validate() error` | 校验配置，所有错误一次返回 |
| `(*Manager).Conn(group, name) (*gorm.DB, error)` | 返回连接池，同一个连接每次返回同一个实例 |
| `(*Manager).MustConn(group, name) *gorm.DB` | 同 `Conn`，出错时 panic，只在启动装配阶段使用 |
| `(*Manager).Default() (*gorm.DB, error)` | 单库约定的连接池，即 `Conn("default", "default")` |
| `(*Manager).MustDefault() *gorm.DB` | 同 `Default`，出错时 panic，只在启动装配阶段使用 |
| `(*Manager).Use(ctx, group, database, fn) error` | 借一个固定连接切到 `database`，在上面调用 `fn` |
| `(*Manager).Borrow(ctx, target) (*gorm.DB, func(), error)` | 借目标库的一条固定连接，返回会话和归还函数 |
| `(*Manager).AddDatabase(group, conn, database) error` | 运行时把库登记到连接上 |
| `(*Manager).Targets(group) ([]Target, error)` | 分组里要处理的目标库，给迁移用 |
| `(*Manager).TargetDSN(t) (string, error)` | 直接连到目标库的 DSN |
| `(*Manager).Groups() []string` | 排好序的分组名 |
| `(*Manager).Conns(group) ([]string, error)` | 排好序的连接名 |
| `(*Manager).Ping(ctx) error` | 逐个 ping 所有连接池，所有错误一次返回 |
| `(*Manager).Close() error` | 按打开的相反顺序关闭所有连接池，多次调用安全 |
| `Register(name, d)` | 注册驱动，在驱动包的 `init()` 里调用 |
| `Drivers() []string` | 排好序的已注册驱动名 |
| `Driver` | 编写驱动用，见[编写驱动](#编写驱动) |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mdb
```

## 测试

```bash
go test ./mdb/...
```

- mdb 包的单元测试用打开时不连数据库的假驱动，不需要真实数据库。`example_test.go` 里的 `ExampleConfig_Validate` 带 `// Output:`，会作为测试运行；`ExampleNew`、`ExampleManager_Use` 要连 MySQL，只编译不运行。
- 各驱动包的单元测试检查切库语句的转义，以及各种 DSN 格式换库之后其他参数不变；sqlite 的单元测试会真的建一个临时数据库文件。
- `mdb/sqlite`、`mdb/oracle` 需要 cgo，`CGO_ENABLED=0` 时 oracle 编译不了，sqlite 的测试会失败。

`Use` 切库、事务、并发不串库、嵌套检测和插入去重这些行为要在真实的数据库上验证。各驱动的集成测试都用 `internal/mdbtest` 里的同一套用例，没有设置对应的环境变量时跳过：

| 驱动 | 环境变量 | DSN 示例 | 账号权限 |
| --- | --- | --- | --- |
| `mysql` | `DRUGOX_TEST_MYSQL_DSN` | `root:secret@tcp(127.0.0.1:3306)/?parseTime=true` | 建库、删库（MySQL 8.0 及以上） |
| `postgres` | `DRUGOX_TEST_POSTGRES_DSN` | `postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable` | 建、删 schema |
| `sqlserver` | `DRUGOX_TEST_SQLSERVER_DSN` | `sqlserver://sa:secret@127.0.0.1:1433?encrypt=disable` | 建库、删库 |
| `oracle` | `DRUGOX_TEST_ORACLE_DSN` | `user="system" password="secret" connectString="127.0.0.1:1521/FREEPDB1"` | 建、删用户（每个租户一个用户） |

```bash
DRUGOX_TEST_MYSQL_DSN='root:secret@tcp(127.0.0.1:3306)/?parseTime=true' \
DRUGOX_TEST_POSTGRES_DSN='postgres://postgres:secret@127.0.0.1:5432/postgres?sslmode=disable' \
go test -race -tags integration ./mdb/...
```

- DSN 不带库名。每个测试建自己的库（或 schema、用户），名字形如 `drugox_mdb_1a2b3c4d`，测试结束后删除。
- 并发用例用 50 个 goroutine 在 1 个、2 个连接的连接池上各随机切库 500 次，配合 `-race` 检查不串库、连接都归还。
- 共用套件还检查“已经有就不插入”（`clause.OnConflict` 写 `Columns` 和 `DoNothing`）：几个事务同时插入同一个值时，各数据库都只插进去一行，也都不返回错误。
- `mdb` 包自己的 `integration_test.go` 是 MySQL 专用的，比共用套件多检查 MySQL 的错误号和服务端连接数。
- 新写的驱动在自己的 `integration_test.go` 里提供一个 `mdbtest.Backend`（驱动名、DSN、建库函数、查当前库和连接 ID 的 SQL），调用 `mdbtest.Run` 即可。
