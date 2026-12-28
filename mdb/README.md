# mdb

`mdb` 按分组名和连接名管理 GORM 连接池。用 `m.Conn(group, name)` 取得连接，调用 `conn.DB()` 取得原生 `*gorm.DB`。

## 特点

| 需求 | 调用 | 对连接池的影响 |
| --- | --- | --- |
| 读取已有连接 | `m.Conn("account", "master")` | 复用现有池 |
| 在一条物理连接上切库 | `cluster.Use(pinned, "shop_01")` | 复用调用方已固定的连接 |
| 从已有连接派生配置 | `cluster.WithDatabase("shop_01")` | 只改写配置副本的 DSN |
| 动态添加独立连接 | `m.AddConn("business", "shop_01", cfg)` | 立即开池并返回连接 |

`Manager` 和 `Connection` 可并发复用。同一管理器中，相同的分组名和连接名总是对应同一个 `Connection`。不同连接即使使用相同的 DSN，也各有自己的池。

`Connection` 只保存连接配置、驱动和 GORM 根句柄。`conn.DB()` 返回这个共享句柄。需要查看连接池统计信息时，可用 `pool, err := conn.DB().DB()` 取得已有的 `*sql.DB`，检查错误后再调用 `pool.Stats()`。获取这两个句柄都不会占用物理连接。

## 快速开始

用 SQLite 内存库运行下面的例子。空导入驱动包会注册对应驱动。

```go
package main

import (
    "fmt"

    "github.com/qq1060656096/drugox/mdb"
    _ "github.com/qq1060656096/drugox/mdb/sqlite"
)

func main() {
    m, err := mdb.New(mdb.Config{
        "account": {"master": {
            Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1,
        }},
    })
    if err != nil {
        panic(err)
    }
    defer m.Close()

    conn := m.MustConn("account", "master")
    var result int
    if err := conn.DB().Raw("SELECT 1").Scan(&result).Error; err != nil {
        panic(err)
    }
    fmt.Println(result)
}
```

应用启动时创建管理器。请求结束时无需归还 `Connection`，也不要自行关闭底层池。应用退出时先停止接收新请求，等在途操作完成后再调用 `m.Close()`。

## 配置

`Config` 是 `map[string]map[string]ConnConfig`。下面的 YAML 展示应用配置里的 `database` 段。由应用负责读取配置和替换环境变量。

```yaml
database:
  account:
    master:
      driver: mysql
      dsn: "${ACCOUNT_DSN}"          # 直连账号库
      max_open_conns: 20
  business:
    cluster_1:
      driver: mysql
      dsn: "${BUSINESS_DSN}"         # 同一实例上的多个库共用这个池
      max_idle_conns: 5
      max_open_conns: 30
      conn_max_lifetime: 3600
      conn_max_idle_time: 300
```

| 字段 | 含义 | 省略或零值 |
| --- | --- | --- |
| `driver` | 已注册的驱动名 | 必填 |
| `dsn` | 驱动的连接串，可能包含密码 | 必填 |
| `max_idle_conns` | 池内最大空闲连接数 | 沿用 `database/sql` 默认值 |
| `max_open_conns` | 池内最大打开连接数 | 不限制 |
| `conn_max_lifetime` | 连接最大寿命，单位秒 | 不限制 |
| `conn_max_idle_time` | 最大空闲时间，单位秒 | 不限制 |

分组名和连接名不能为空，四个池参数均不得为负数。`Config.Validate()` 只检查配置和驱动注册情况。`New` 先校验整份配置，再按分组名、连接名依次打开池。任意一个失败都会关闭已打开的池。`mdb.New(nil)` 可以创建空管理器。

## 单库

`MustConn` 适合启动时获取必需的连接，失败会 panic。运行时通过 `Conn` 处理错误。

```go
conn, err := m.Conn("account", "master")
if err != nil {
    return err
}
return conn.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
    if err := tx.Create(&account).Error; err != nil {
        return err
    }
    return tx.Create(&profile).Error
})
```

事务中的所有操作都使用回调传入的 `tx`。再次调用 `conn.DB()` 取得的仍是池上的原始句柄。

## 动态添加连接

如果连接信息来自配置或业务登记表，构造 `mdb.ConnConfig` 后直接传给 `AddConn`。只有数据库名不同，可以从现有连接派生配置。

```go
base, err := m.Conn("business", "cluster_1")
if err != nil {
    return err
}
cfg, err := base.WithDatabase("shop_01")
if err != nil {
    return err
}
cfg.MaxOpenConns = 5
shop, err := m.AddConn("business", "shop_01", cfg)
if err != nil {
    return err
}
return shop.DB().WithContext(ctx).Create(&order).Error
```

- `WithDatabase` 由驱动改写 DSN，保留池参数。修改返回的配置不会改变来源连接。不要把配置或 DSN 写入日志。
- `AddConn` 成功后，`m.Conn("business", "shop_01")` 返回上例的 `shop`。失败时不会留下登记，可以重试。
- 注册和关闭串行执行。开池期间可以查询其他已登记连接。同一组内即使配置相同，重复注册也返回 `ErrConnExists`，原连接保持不变。
- 所有池保留到 `Manager.Close`。使用独立池时要同时考虑池数量和单池上限。

## 多租户

### 登记新库

应用在自己的配置或登记表中维护租户与分组、连接、库名的关系。先验证当前身份有权访问目标库，再把可信库名传给 `Use` 或 `WithDatabase`。驱动校验和转义标识符，租户的授权和同库的数据过滤由应用完成。

多个库共享连接池时，新增的库可直接用 `Use` 切换，无需在 mdb 中登记。需要独立池时见[动态添加连接](#动态添加连接)。

```go
cluster, err := m.Conn("business", "cluster_1")
if err != nil {
    return err
}
return cluster.DB().WithContext(ctx).Connection(func(pinned *gorm.DB) error {
    db, err := cluster.Use(pinned, "shop_01")
    if err != nil {
        return err
    }
    return db.Transaction(func(tx *gorm.DB) error {
        return tx.Create(&order).Error
    })
})
```

### 回调里的规矩

1. GORM 的 `Connection` 固定一条物理连接。将回调传入的 `pinned` 交给同一个池的 `Use`。
2. 先切库，再查询或开启事务。切库失败时立即返回错误。普通读写用返回的 `db`，事务中用 `tx`。
3. 回调结束时 GORM 归还连接。不要把这些会话带出回调或交给其他并发任务。
4. 物理连接可能保留上次选择的库。每次取得连接都要先切库。直接在共享池的 `cluster.DB()` 上访问业务表可能读写其他租户的数据。

### 不要嵌套 Use

切库改变整条物理连接的状态。同一连接上再次切库，先前的会话也会看到新库。需要操作多个库时，分别执行独立的 `Connection` 回调。

所有共享库共用一个 `max_open_conns` 上限。持有一条连接时再等待同池的另一条连接，可能耗尽池并相互等待。建议给上下文设置截止时间。切库依赖后端会话状态，代理也需要保持同一后端会话。

## 日志和 GORM 配置

`Config` 定义每个连接的驱动、连接串和池参数。传给 `New` 的 `Option` 对整个管理器生效，启动时打开的池和后续用 `AddConn` 添加的池都使用这些选项。

```go
m, err := mdb.New(cfg,
    mdb.WithLogger(slog.Default().With("component", "mdb")),
    mdb.WithGormConfig(func(c *gorm.Config) {
        c.TranslateError = true
    }),
)
```

`WithLogger` 多次设置时以最后一次为准。省略或最后传入 `nil` 时使用 `slog.Default()`。默认记录错误和超过 200 毫秒的慢查询，忽略记录不存在的错误。日志包含 `group`、`connection`。调用 `Use` 时，只有切库语句和返回的会话会附加 `database`，其他会话的日志不受影响。

每次开池都会创建独立的 `gorm.Config`。多个 `WithGormConfig` 回调按传入顺序执行，忽略 nil。设置自定义 `Logger` 后，切库会保留它。回调中不要在同一管理器上调用 `AddConn` 或 `Close`。

## 驱动

根据需要空导入 `github.com/qq1060656096/drugox/mdb/<驱动名>`。

| 驱动名 | `Use` 的目标 | `WithDatabase` 的效果 |
| --- | --- | --- |
| `mysql` | 数据库 | 改写 DSN 中的库名 |
| `postgres` | schema | 设置 `search_path` |
| `sqlserver` | 数据库 | 设置 `database` |
| `oracle` | schema | 设置 `CURRENT_SCHEMA` |
| `sqlite` | 不支持 | 不支持 |

### MySQL

DSN 例如 `user:password@tcp(localhost:3306)/shop?parseTime=true`。共享池可以省略 `shop`。驱动使用反引号转义库名，切库时执行 `USE`。

### PostgreSQL

支持 URL 和 keyword/value 两种 DSN。传入的是当前数据库内的 schema 名，驱动按原样引用，区分大小写。`Use` 通过 `regnamespace` 检查 schema 是否存在后再设置 `search_path`。访问其他 schema 下的对象需要写全名，如 `public.plans`。

### SQL Server

支持 URL、ADO 和 ODBC 三种 DSN。切库用 `USE [库名]`。驱动还为 GORM 的 `OnConflict` 处理按指定列判断冲突的插入。

### Oracle

使用 godror，需要 cgo 和 Oracle Instant Client。DSN 例如 `user="app" password="secret" connectString="localhost:1521/FREEPDB1"`。驱动按 Oracle 非引号标识符规则把传入的 schema 名转换为大写。切换 schema 不会授予额外权限。多租户共享池需避免不同连接池复用保留了旧 schema 的 OCI 会话。

### SQLite

需要 cgo。每个文件对应一个数据库，另开文件用新 DSN 调用 `AddConn`。数据库文件所在目录需要事先创建。使用 `:memory:` 时建议设置 `max_open_conns: 1`，否则不同物理连接各有一个内存库。并发写入文件库可结合业务设置 `_busy_timeout` 和 `_txlock=immediate`。

### 自定义驱动

实现 `mdb.Driver`，在驱动包的 `init` 中调用 `mdb.Register(name, driver)`。驱动负责提供 GORM 方言、生成切库语句和派生 DSN。切库和派生配置都应校验目标名并按数据库规则处理转义，切换到不存在的库应报错。不支持的操作返回 `mdb.ErrUseNotSupported`。

## 不做的事

- 不预设默认组或连接，不自动回退到其他连接。
- 不管理租户映射、库名清单、迁移目标或建库流程。
- 不注入请求上下文，不包装 GORM 事务，不管理调用方的物理连接租期。

## 错误处理

用 `errors.Is` 判断哨兵错误。配置、驱动和 SQL 执行错误通过返回值交给调用方处理。

`Ping` 和 `Close` 通过每个连接的 GORM 根句柄获取底层池。如果获取失败，管理器会继续处理其余连接，并在汇总错误中标明操作、分组名和连接名。`Close` 还会尝试直接关闭 GORM 配置中的连接池。

| 错误 | 含义 |
| --- | --- |
| `ErrUnknownDriver` | 驱动未注册，检查是否已空导入 |
| `ErrConnNotFound` | 分组和连接名未匹配到池 |
| `ErrConnExists` | 注册时同组已有同名连接 |
| `ErrClosed` | 管理器已关闭 |
| `ErrInvalidConnection` | 切库参数是普通池、其他池的会话、模拟执行会话或事务等无效句柄 |
| `ErrUseNotSupported` | 驱动不支持切库或配置派生 |

## API 一览

| 调用 | 用途 |
| --- | --- |
| `Register(name, driver)` | 注册驱动，空名、nil 驱动或重名时 panic |
| `cfg.Validate() error` | 检查配置，不连接数据库 |
| `New(cfg, opts...) (*Manager, error)` | 创建管理器并按配置打开连接池 |
| `WithLogger(l *slog.Logger) Option` | 指定 SQL 日志的接收者 |
| `WithGormConfig(fn func(*gorm.Config)) Option` | 在每次开池前修改 GORM 配置 |
| `m.Conn(group, name) (*Connection, error)` | 获取已有连接 |
| `m.MustConn(group, name) *Connection` | 获取已有连接，失败时 panic |
| `m.AddConn(group, name, cfg) (*Connection, error)` | 打开、登记并返回新连接 |
| `m.Ping(ctx) error` | 检查所有池，汇总错误 |
| `m.Close() error` | 关闭所有池，重复调用返回第一次的结果 |
| `conn.DB() *gorm.DB` | 获取原生 GORM 句柄 |
| `conn.Use(pinned, name) (*gorm.DB, error)` | 在调用方固定的连接上切库 |
| `conn.WithDatabase(name) (ConnConfig, error)` | 派生独立连接配置 |

## 测试

```bash
go test -race ./mdb/...
go test -race -tags integration -count=1 ./mdb/...
```

单元测试使用 SQLite 和测试驱动。集成测试需要设置下表中的环境变量，缺少配置的驱动会跳过。请使用隔离的测试实例，测试会创建并清理临时数据库或 schema。

| 驱动 | 环境变量 | 要求 |
| --- | --- | --- |
| MySQL | `DRUGOX_TEST_MYSQL_DSN` | 能建库和删库 |
| PostgreSQL | `DRUGOX_TEST_POSTGRES_DSN` | 能创建和删除 schema |
| SQL Server | `DRUGOX_TEST_SQLSERVER_DSN` | 能建库和删库 |
| Oracle | `DRUGOX_TEST_ORACLE_DSN` | 能创建和删除用户，能在对应 schema 建表和读写 |

四个可切库驱动共用 `mdb/internal/mdbtest` 的测试，覆盖切库失败、写后读、并发切库、原生事务、派生独立池和插入冲突。
