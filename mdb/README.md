# mdb

简体中文 | [English](README.en.md)

`mdb` 按**分组名和连接名**管理连接池。应用启动时创建 `Manager`，业务代码从 `conn.DB()` 取得原生 `*gorm.DB`，用 GORM 读写和开启事务。

## 特点

| 场景 | 用法 |
| --- | --- |
| [在模块间传递默认库和事务](#默认库和上下文) | 仓储用 `mdb.Default.DB(ctx)` 取库，事务用 `mdb.Default.Transaction(ctx, fn)` |
| [单库读写](#单库) | 用 `m.Conn("business", "master")` 找到连接，复用 `conn.DB()` |
| [多次写入一起提交](#事务) | 在 `db.Transaction` 回调中用同一个 `tx` 完成所有写入 |
| [多个请求并发下单](#并发事务) | 共享 `db`，每个请求单独调用 `Transaction` |
| [给新库分配独立的池](#动态添加连接) | 调用 `AddConn`，配置可以用 `WithDatabase` 从已有连接派生 |
| [多个租户库共用一个池](#多租户) | 在 GORM 的 `Connection` 回调里先 `Use` 切库，再读写或开启事务 |

**普通请求结束时无需归还 `mdb.Connection`。** `database/sql` 负责复用物理连接，应用退出时再用 `m.Close()` 统一关闭所有池。

## 快速开始

在已引入 drugox 的 Go 模块中，把代码保存为 `main.go`，执行 `go run main.go`。示例用 SQLite 内存库写入商品、查询库存，输出 `3`。需要启用 cgo，无需启动数据库服务。

```go
package main

import (
    "context"
    "fmt"

    "github.com/qq1060656096/drugox/mdb"
    _ "github.com/qq1060656096/drugox/mdb/sqlite"
)

// Product 记录商品库存。
type Product struct {
    ID    uint
    Stock int
}

// Order 记录一次购买，每次购买一件商品。
type Order struct {
    ID        uint
    ProductID uint
}

func main() {
    m, err := mdb.New(context.Background(), mdb.Config{
        "business": {
            "master": {Driver: "sqlite", DSN: ":memory:", MaxOpenConns: 1},
        },
    })
    if err != nil {
        panic(err)
    }
    defer m.Close()

    db := m.MustConn("business", "master").DB()
    if err := db.AutoMigrate(&Product{}, &Order{}); err != nil {
        panic(err)
    }
    p := Product{Stock: 3}
    if err := db.Create(&p).Error; err != nil {
        panic(err)
    }

    var saved Product
    if err := db.Where("id = ?", p.ID).First(&saved).Error; err != nil {
        panic(err)
    }
    fmt.Println(saved.Stock) // 3
}
```

`business` 是分组名，`master` 是组内的连接名。两个名字都由应用指定。`MustConn` 适合启动时获取必需的连接，找不到时会 panic。运行时用 [`Conn`](#单库) 获取连接并处理错误。

## 配置

`mdb.Config` 是两层映射，`cfg[分组名][连接名]` 对应一个 `mdb.ConnConfig`。下面的 MySQL 配置里，`master` 直连 `shop_01`，`cluster_1` 供多个库共享。

```yaml
database:
  business:
    master:
      driver: mysql
      dsn: "${SHOP_DSN}"
      max_open_conns: 10
    cluster_1:
      driver: mysql
      dsn: "${CLUSTER_DSN}"
      max_open_conns: 30
      max_idle_conns: 5
      conn_max_lifetime: 3600
      conn_max_idle_time: 300
      open_timeout: 5
```

应用负责替换环境变量，把 `database` 段解码为 `mdb.Config`，并空导入所需的[驱动](#驱动)。上例需要 `import _ "github.com/qq1060656096/drugox/mdb/mysql"`。连接串可能包含密码，避免把它写入日志。

| 配置键 | Go 字段 | 含义 | 省略或为零时 |
| --- | --- | --- | --- |
| `driver` | `Driver` | 已注册的驱动名 | 必填 |
| `dsn` | `DSN` | 驱动使用的连接串 | 必填 |
| `max_open_conns` | `MaxOpenConns` | 池内最多打开的物理连接数 | 不限制 |
| `max_idle_conns` | `MaxIdleConns` | 最多保留的空闲连接数 | 沿用 `database/sql` 默认值 |
| `conn_max_lifetime` | `ConnMaxLifetime` | 物理连接的最长寿命，单位秒 | 不限制 |
| `conn_max_idle_time` | `ConnMaxIdleTime` | 物理连接的最长空闲时间，单位秒 | 不限制 |
| `open_timeout` | `OpenTimeout` | 打开连接池时等待数据库应答的时间，单位秒 | 10 秒 |

分组名和连接名不能为空，各项数值均不能为负数。URL 形式的 DSN 里，用户名和密码的特殊字符要做百分号编码（`@` 写成 `%40`、`/` 写成 `%2F`、`?` 写成 `%3F`、`#` 写成 `%23`、`%` 写成 `%25`），解析不了时校验不通过；MySQL 的 DSN 不是 URL，密码照原样写。`cfg.Validate()` 校验配置和驱动注册情况，不访问数据库。`mdb.New(ctx, cfg)` 先校验全部配置，再按分组名和连接名依次开池。任何一个池打开失败，管理器都会关闭此前打开的池。

数据库接受连接却不应答时，开池最多等 `open_timeout`，报错带有分组名和连接名，如 `mdb: open business.cluster_1: no response within 5s (open_timeout): context deadline exceeded`。取消 `ctx` 可以提前结束等待。池打开后，后续语句由各次调用自己的 `ctx` 限制。

### 日志和 GORM 配置

`New` 的选项对整个管理器生效，包括后续用 `AddConn`、`AcquireConn` 或 `ResolveConn` 打开的连接。

```go
func openManager(ctx context.Context, cfg mdb.Config) (*mdb.Manager, error) {
    return mdb.New(ctx, cfg,
        mdb.WithLogger(slog.Default().With("component", "mdb")),
        mdb.WithGormConfig(func(c *gorm.Config) {
            c.TranslateError = true
        }),
    )
}
```

- `WithLogger` 指定 SQL 日志的接收者。多次设置以最后一次为准，省略或最后传入 `nil` 时使用 `slog.Default()`。
- 失败的 SQL 按 ERROR 记，超过 200 毫秒的按 WARN 记，记录不存在不算失败。其余的按 DEBUG 记，接收者启用 DEBUG 时才写出来，应用里是把配置的 `log.level` 改成 `debug`，见 [mlog：级别](../mlog/README.md#级别)。只看某一条时调用 `db.Debug()`，它按 INFO 记。
- 日志里的 SQL 带参数值，方便排查。写入身份证号、手机号等敏感数据的语句，用 `logger.Discard`（`gorm.io/gorm/logger`）单独不记，其他语句照常记：

  ```go
  // 参数里有身份证号，这条语句不写 SQL 日志
  err = db.Session(&gorm.Session{Logger: logger.Discard}).Create(&rec).Error
  if mdb.IsDuplicatedKey(db, err) {
      return biz.ErrIDNumberTaken
  }
  return err
  ```

  这样只关掉 SQL 日志，错误本身也可能带值。MySQL、SQL Server 的唯一键冲突会写出重复的值，如 `Duplicate entry '110101199001011234' for key ...`，原样返回时会出现在上层的日志里，如 `http request failed` 的 `error.msg`。所以要像上面这样换成业务错误，不要用 `%w` 包住原来的错误，见[唯一键冲突](#唯一键冲突)。
- 日志带有 `group` 和 `connection`。切库语句和切库后的会话还带有 `database`。
- 每次开池都会创建独立的 `gorm.Config`，按顺序执行 `WithGormConfig` 回调，跳过 `nil`。自定义的 `Logger` 在切库时保留。回调内不要对同一管理器调用 `AddConn`、`AcquireConn`、`ResolveConn` 或 `Close`。
- GORM 自动写的时间（`CreatedAt`、`UpdatedAt`、`gorm.DeletedAt`）用 UTC，和进程的时区无关。要换成别的时钟时在回调里设置 `NowFunc`。

## 默认库和上下文

`m.Default()` 等价于 `m.Conn("default", "default")`。它和 `m.MustDefault()` 都返回 `*mdb.Connection`，后者在找不到连接时 panic。调用 `conn.DB()` 取得 GORM 根句柄。

`mdb.Default` 是一个 `mdb.Database` 角色。`app` 在模块启动、HTTP、命令、任务和消费者入口绑定默认库。单独使用 `mdb` 时，先在入口绑定句柄。

```go
// 仅在独立使用 mdb 时手动绑定。app 已在入口绑定默认库。
ctx = mdb.Default.WithDB(ctx, m.MustDefault().DB())
```

多次操作要一起提交时，`service` 开启事务，`biz` 把回调的上下文传给各个仓储。普通操作和事务内的操作都由 `data` 按相同方式取库。

```go
// service
func (s *OrderService) PlaceOrder(ctx context.Context, id uint64) error {
    return mdb.Default.Transaction(ctx, func(txCtx context.Context) error {
        return s.uc.PlaceOrder(txCtx, id)
    })
}

// data
func (r *orderRepo) Save(ctx context.Context, order *Order) error {
    db, err := mdb.Default.DB(ctx)
    if err != nil {
        return err
    }
    return db.Create(order).Error
}
```

普通操作直接传原来的 `ctx`。`DB(ctx)` 会为 GORM 会话附上当前上下文，复用绑定的池或事务，不保证返回同一个 Go 指针。

其他角色可用 `const audit mdb.Database = "audit"` 声明。事务只覆盖子上下文中的当前角色。未绑定时返回 `ErrDatabaseNotFound`。`app` 项目里在哪些地方绑定，见 [app：用第二个数据库](../app/README.md#用第二个数据库)。使用 GORM 原生事务时，在回调内用 `txCtx := mdb.Default.WithDB(ctx, tx)` 显式绑定。事务或固定连接回调结束后，不能再使用相应的子上下文。

## 单库

连接配置没有替换时，在同一个管理器中多次调用 `m.Conn("business", "master")` 会得到同一个 `*mdb.Connection`。它的 `DB()` 返回共享的 GORM 根句柄。获取这两个对象都不会占用物理连接。

```go
func loadProduct(ctx context.Context, m *mdb.Manager, id uint) (Product, error) {
    conn, err := m.Conn("business", "master")
    if err != nil {
        return Product{}, err
    }
    var p Product
    err = conn.DB().WithContext(ctx).Where("id = ?", id).First(&p).Error
    return p, err
}
```

可以把 `conn.DB()` 传给多个仓储。每次请求从根句柄调用 `db.WithContext(ctx)`，查询条件和结果变量留在当前操作里。不要把已经调用过 `Where` 的查询对象存起来供其他请求复用。

### 增删改查

下面各行是独立操作，`db` 来自 `conn.DB().WithContext(ctx)`，`p` 是一个 `Product` 变量，`id` 是商品主键。

| 操作 | GORM 调用 |
| --- | --- |
| 新增 | `db.Create(&Product{Stock: 3}).Error` |
| 按主键查询 | `db.Where("id = ?", id).First(&p).Error` |
| 修改库存 | `db.Model(&Product{}).Where("id = ?", id).Update("stock", 5).Error` |
| 按主键删除 | `db.Where("id = ?", id).Delete(&Product{}).Error` |

### 事务

下单时，把扣库存和写订单放进同一个 `Transaction`。在更新语句里判断库存是否充足，受影响的行数为零就停止下单。写订单失败时，库存也会回滚。

```go
func buyOne(db *gorm.DB, productID uint) error {
    return db.Transaction(func(tx *gorm.DB) error {
        result := tx.Model(&Product{}).
            Where("id = ? AND stock > 0", productID).
            UpdateColumn("stock", gorm.Expr("stock - 1"))
        if result.Error != nil {
            return result.Error
        }
        if result.RowsAffected == 0 {
            return errors.New("product unavailable")
        }
        return tx.Create(&Order{ProductID: productID}).Error
    })
}
```

调用 `buyOne(conn.DB().WithContext(ctx), id)` 即可。回调返回 `nil` 时 GORM 提交事务，返回错误时回滚。提交本身也可能失败，调用方要检查 `Transaction` 返回的错误。

**事务中再次调用 `conn.DB()` 会回到连接池。** 原生 GORM 事务需要跨仓储时，在回调内用 `mdb.Default.WithDB(ctx, tx)` 绑定 `tx`，把得到的子上下文传给仓储。

### 并发事务

三个 goroutine 可以共享 `conn.DB()` 返回的根句柄，各自开启一个事务。每个事务执行期间占用一条物理连接。池满时，后续事务会等待可用连接，或在上下文取消、超时时返回错误。

```go
func buyThree(ctx context.Context, db *gorm.DB, productID uint) error {
    var wg sync.WaitGroup
    var results [3]error
    for i := range results {
        wg.Go(func() {
            results[i] = buyOne(db.WithContext(ctx), productID)
        })
    }
    wg.Wait()
    return errors.Join(results[:]...)
}
```

`WaitGroup` 只负责等三个任务完成。三个事务独立提交或回滚，某一个失败不会撤销另外两个已经提交的订单。如果要求三笔订单一起成功，就在一个事务里依次写入。

要在[快速开始](#快速开始)里试跑，把 `buyOne` 和 `buyThree` 加到 `main.go`，补充导入 `errors`、`sync` 和 `gorm.io/gorm`。在 `var saved Product` 前插入下面的调用。

```go
if err := buyThree(context.Background(), db, p.ID); err != nil {
    panic(err)
}
```

再次执行 `go run main.go`，库存从 `3` 变成 `0`。示例的 `MaxOpenConns` 为 1，所以即使三个任务并发发起，三个事务也会依次执行。

## 动态添加连接

运行时拿到完整的连接配置后，调用 `m.AddConn(ctx, group, name, cfg)` 即可打开并登记独立的池。如果所有连接都来自业务登记表，可以先用 `mdb.New(ctx, nil)` 创建空管理器。

假设新库 `shop_02` 位于 `cluster_1`，使用相同的账号，但需要单独限制连接数。可以用 `WithDatabase` 复制配置，只改库名和连接数上限。

```go
func addShop(ctx context.Context, m *mdb.Manager, database string) (*mdb.Connection, error) {
    base, err := m.Conn("business", "cluster_1")
    if err != nil {
        return nil, err
    }
    cfg, err := base.WithDatabase(database)
    if err != nil {
        return nil, err
    }
    cfg.MaxOpenConns = 5
    return m.AddConn(ctx, "business", database, cfg)
}
```

- `WithDatabase` 只改写配置副本的 DSN，保留池参数。它不会建库、开池或改变原连接。目标库应提前准备好。
- 调用一次 `addShop(ctx, m, "shop_02")` 成功后，后续请求用 `m.Conn("business", "shop_02")` 直接取连接。这里用库名作为连接名是应用自己的约定。
- 同组重名会返回 `ErrConnExists` 并保留原连接。开池失败不会留下登记，可以修正配置后重试。
- 开池只按连接名排队。某个库挂起时，查找、打开其他连接和关闭管理器都不受影响。`ctx` 限制排队和开池的等待时间，不影响已经打开的池。取消后调用立即返回，晚到的连接会被关闭。
- 不同连接即使 DSN 相同，也各自计算上限。20 个池各允许 5 条连接，这些池在一个应用实例中合计最多可打开 100 条物理连接。

### 运行中更换连接池

如果同名连接的配置可能变化，每个请求都用最新配置调用 `AcquireConn`，在请求结束时释放。`Conn` 和 `MustConn` 只返回当前池，不延长它的生命周期。

```go
conn, release, err := m.AcquireConn(ctx, "business", name, cfg)
if err != nil {
    return err
}
defer release()
return handle(ctx, conn.DB())
```

配置相同就复用当前池。配置变化时先打开新池，成功后才替换。配置相同的并发调用只开一次池，共用结果。某个调用取消不影响其他调用，全部取消时才放弃开池。开池失败会返回错误，原池保留，下次可以重试。传入 `mdb.ConnConfig{}` 只查找由 `New` 或 `AddConn` 显式登记的池。

如果每次请求都从登记表读取地址，用 `m.ResolveConn(ctx, "business", lookup)`，释放方式相同。把查询放在 `lookup func() (string, mdb.ConnConfig, error)` 里，返回连接名、配置和错误。查询期间如果同名池刚被替换，且配置与查询结果不一致，管理器会重新查询，避免迟到的结果把连接切回旧地址。回调在锁外执行，可能执行多次，只做读取。

已经取得旧池的调用可以继续使用它，直到最后一个调用释放。`release` 可以重复调用。切换期间两个池各自计算连接数上限，管理器关闭时仍有人使用的池也会等到释放后才关闭。

## 多租户

应用先根据租户身份查找已授权的目标，再决定如何取库。租户数、库数和连接池数可以不同。

| 数据如何存放 | 应用如何访问 |
| --- | --- |
| 多个租户共用同一张表 | 取同一个连接，读写时由应用按 `tenant_id` 隔离数据 |
| 每个库有独立的池 | 按登记的分组名和连接名取库，使用[单库](#单库)写法 |
| 多个库共用一个池 | 先固定物理连接，再切换到目标库或 schema |

### 共享池切库

直接在 `cluster.DB()` 上先执行 `USE` 再查询，两条 SQL 可能落到不同的物理连接上。GORM 的 `Connection` 回调可以固定一条连接。**先固定连接，再调用 `Use`，最后按需开启事务。**

```go
func buyInShop(ctx context.Context, m *mdb.Manager, database string, id uint) error {
    cluster, err := m.Conn("business", "cluster_1")
    if err != nil {
        return err
    }
    return cluster.DB().WithContext(ctx).Connection(func(pinned *gorm.DB) error {
        db, err := cluster.Use(pinned, database)
        if err != nil {
            return err
        }
        return buyOne(db, id)
    })
}
```

这里复用了[事务](#事务)里的 `buyOne`。如果只查商品，把 `return buyOne(db, id)` 换成 `var p Product` 和 `return db.Where("id = ?", id).First(&p).Error` 即可。

| 操作 | 是否固定物理连接 | 是否把整个回调放进事务 |
| --- | --- | --- |
| `db.WithContext(ctx)` | 否 | 无回调 |
| `db.Connection(fn)` | 是 | 否 |
| `db.Transaction(fn)` | 是 | 是 |

### 回调里的规矩

1. **每次取得共享池的物理连接都要先切库。** 连接可能保留上一次选择的库。直接在 `cluster.DB()` 上访问业务表可能读写其他租户的数据。
2. 把同一池的 `pinned` 传给 `Use`。切库失败立即返回错误，成功后只用返回的 `db` 读写。开启事务后只用 `tx`。
3. `Connection` 回调结束时，GORM 把物理连接归还给连接池。`pinned`、切库后的 `db` 和 `tx` 只在各自回调内使用，不要传给其他 goroutine。

### 不要嵌套 Use

同一条物理连接上的库选择会影响整个会话。再次切库后，先前拿到的句柄也会访问新库。要访问另一个库，先结束当前回调，再单独调用 `Connection`。

持有连接时再等待同池的另一条连接，可能耗尽池并相互等待。生产环境建议为请求设置截止时间。如果经过数据库代理，确认回调期间的语句始终落在同一个后端会话上。

### 登记新库

在应用的登记表里维护租户与分组名、连接名、库名的映射。传给 `Use` 和 `WithDatabase` 的库名应来自已授权的映射，不能直接采用请求里的字符串。

- 共享池新增一个库时，更新映射即可。下一次请求用现有连接切到新库。
- 需要独立池时，在每个应用实例上[添加连接](#动态添加连接)。`AddConn` 只更新当前管理器，重启后需要重新加载。

## 检查和关闭连接池

`m.Ping(ctx)` 检查 `mdb.New` 按配置打开的池。运行中用 `AddConn`、`AcquireConn` 或 `ResolveConn` 打开的池不检查，它们的故障只影响用到它们的请求。查看某个池的使用情况时，调用 `pool, err := conn.DB().DB()`，检查错误后读取 `pool.Stats()`。其中 `InUse` 表示正在使用的连接数，`WaitCount` 表示累计等待连接的次数。

应用退出时，先停止接收新请求，等待后台任务和在途请求结束，再调用 `m.Close()`。重复调用会返回第一次关闭的结果。业务代码不要自行关闭管理器持有的 `*sql.DB`。

## 驱动

空导入 `github.com/qq1060656096/drugox/mdb/<驱动名>` 即可注册。各驱动对“库”的定义不同。

| 驱动名 | `Use` 切换的目标 | `WithDatabase` 如何修改连接串 |
| --- | --- | --- |
| [`mysql`](#mysql) | 数据库 | 替换库名 |
| [`postgres`](#postgresql) | 当前数据库内的 schema | 设置 `search_path` |
| [`sqlserver`](#sql-server) | 数据库 | 设置 `database` |
| [`oracle`](#oracle) | 当前服务内的 schema | 设置 `CURRENT_SCHEMA` |
| [`sqlite`](#sqlite) | 不支持 | 不支持 |

### MySQL

连接串示例为 `user:password@tcp(localhost:3306)/shop_01?parseTime=true`。共享池可省略库名，保留 `/`。驱动用反引号引用库名，执行 `USE` 切库。

### PostgreSQL

支持 URL 和 keyword/value 两种连接串。schema 名按原样引用，区分大小写。`Use` 先通过 `regnamespace` 检查 schema 是否存在，再设置 `search_path`。访问其他 schema 下的表时写全名，如 `public.plans`。要访问另一数据库，需提供对应的 DSN 并另开连接池。

驱动打开了 GORM 的 `QueryFields`：查询写明模型的各个列，不用 `SELECT *`，所以模型里的列都要在表里。这样迁移给表加列时，运行中的旧实例不受影响。手写的 `SELECT *` 和不带列名的 `clause.Returning{}`（`RETURNING *`）仍然会失败：pgx 在每条连接上缓存了语句，加列后每条连接报一次 `cached plan must not change result type`，在事务里失败时整个事务回滚。手写 SQL 时写明列名。

### SQL Server

支持 URL、ADO 和 ODBC 三种连接串。切库执行 `USE [库名]`。插入使用 `clause.OnConflict` 时，驱动按 `Columns` 指定的列判断冲突。

表上有 `AFTER INSERT` 触发器（如审计）时照常新建，自增 ID 等数据库生成的列也能取回。SQL Server 不允许对这种表直接返回结果，驱动收到这个错误后改成经临时表返回，每次新建多一次往返。两种情况例外：

- `INSTEAD OF INSERT` 触发器自己决定怎么插入，新建成功但取不回自增 ID，值是 0。
- 打开了 `XACT_ABORT`（默认关闭）时新建失败，报 `cannot insert into a table with triggers while XACT_ABORT is ON`：第一次的错误已经让事务回滚。

服务器重启、主备切换或 `KILL` 会断开池里的空闲连接。空闲超过 1 秒的连接再次使用前，驱动先检查一次，断开的换成新连接，请求不会因此失败。连续使用的连接不检查，没有额外的往返。断开时正在执行的 SQL 仍然返回错误。用 `sql.Conn.Raw` 取到的是包装后的连接，内嵌 `*mssql.Conn`，不能直接断言成 `*mssql.Conn`。批量写入用 `mssql.CopyIn`，不受影响。

`ctx` 到期时，驱动通知服务器取消，再等服务器确认。慢查询和锁等待能按时取消，但网络挂起（连接没断，也收不到数据）时等不到确认，调用会一直不返回。所以在连接串里加 `connection timeout`（秒，默认不限），如 `sqlserver://...?database=shop&connection+timeout=300`。它限制每次等数据的时间：网络挂起时，调用在 `ctx` 到期后最多再等两倍的 `connection timeout` 返回。执行时间超过它的 SQL 也会被断开，报 `i/o timeout`，所以要比最慢的 SQL 长，包括迁移里建索引这样的语句。

### Oracle

使用 godror，编译需要 cgo，运行需要 Oracle Instant Client。连接串示例为 `user="app" password="secret" connectString="localhost:1521/FREEPDB1"`。驱动把 schema 名转成大写，例如 `shop_01` 对应 `SHOP_01`。切换 schema 不会授予额外权限。使用 OCI 会话池时，要避免复用带有其他租户 schema 状态的会话。

让 `max_idle_conns` 等于 `max_open_conns`。超过空闲上限的连接一归还就断开，下一批请求又要重新登录；Oracle 每条连接对应一个服务器进程，并发高时反复登录会被监听器拒绝，报 `ORA-12516`。生成的 Oracle 项目已经这样配置。

### SQLite

需要 cgo。文件库的父目录必须已存在。要打开另一文件，使用新 DSN 调用 `AddConn`。使用 `:memory:` 时，每条物理连接都有自己的内存库，因此快速开始把 `MaxOpenConns` 设为 1。

文件库有多个进程并发写入时，先读后写的事务可能在升级写锁时失败。可以在 DSN 中使用 `_txlock=immediate`，让写事务在开始时就申请写锁，配合 `_busy_timeout` 限制等待时间。

生成的 SQLite 项目把 `max_open_conns` 设为 1，避免一个进程的几条连接同时写入。读也共用这一条连接：没有关闭 `Rows` 或没有结束事务之前，其他读写和 `Ping` 都在等。所以不要边读 `Rows` 边往客户端写，也不要在事务里往客户端写：客户端收得慢时，整个服务都会停住。按主键分批查，每批读完再写给客户端。必须边读边写时，把 `max_open_conns` 调大，在 WAL 模式下读不会挡住写。

### 自定义驱动

实现 [`mdb.Driver`](driver.go)，在驱动包的 `init` 中调用 `mdb.Register(name, driver)`。`Dialector` 提供 GORM 方言，初始化时要访问数据库的方言应随传入的 `ctx` 停止。`UseStatement` 生成切库语句，`DSNWithDatabase` 派生连接串。驱动负责校验并正确转义目标名，切换到不存在的目标时应报错。不支持的操作返回 `mdb.ErrUseNotSupported`。

## 不做的事

- 不预设默认分组或连接，也不会在查找失败时回退到其他库。
- 不建库、不管理迁移目标。租户映射、授权以及同库数据隔离由应用负责。
- 角色不负责识别租户或创建连接池，绑定哪个句柄由应用决定。

## 错误处理

用 `errors.Is(err, mdb.ErrConnNotFound)` 这类判断识别错误。`Ping` 和 `Close` 会继续处理其余连接，并汇总错误，错误中包含操作、分组名和连接名。如果无法从 GORM 根句柄取得底层池，`Close` 还会尝试直接关闭 GORM 配置中的池。

| 错误 | 检查项 |
| --- | --- |
| `ErrUnknownDriver` | 驱动名是否正确，是否空导入了驱动包 |
| `ErrDatabaseNotFound` | 上下文中没有绑定此角色的句柄 |
| `ErrGroupNotFound` | 列举连接时找不到分组 |
| `ErrConnNotFound` | 分组名、连接名是否匹配，动态添加的连接是否已经登记 |
| `ErrConnExists` | 同组是否已经有同名连接。原连接会保留 |
| `ErrClosed` | 管理器是否已经关闭 |
| `ErrInvalidConnection` | 是否把同一池的 `Connection` 回调参数传给了 `Use`。普通池句柄、事务、其他池的连接和 `DryRun` 会话都不可用 |
| `ErrUseNotSupported` | 当前驱动是否支持切库或派生连接串 |

### 唯一键冲突

用唯一索引保证不重复，插入或更新失败时用 `mdb.IsDuplicatedKey` 判断是不是撞上了主键或唯一索引，再换成自己的业务错误。五种数据库写法相同，不用打开 GORM 的 `TranslateError`，原始错误也保留着：

```go
var ErrOrderExists = errors.New("order: already exists")

type Order struct {
    ID uint
    No string `gorm:"size:64;uniqueIndex"`
}

func createOrder(ctx context.Context, order *Order) error {
    db, err := mdb.Default.DB(ctx)
    if err != nil {
        return err
    }
    if err := db.Create(order).Error; mdb.IsDuplicatedKey(db, err) {
        return ErrOrderExists
    } else if err != nil {
        return fmt.Errorf("order: create: %w", err)
    }
    return nil
}
```

- 它不说明撞上的是哪个索引。表上有几个唯一索引、要返回不同的错误时，再按业务字段查一次。
- PostgreSQL 的事务里撞上之后，整个事务都不能再用，接着执行的 SQL 报 `current transaction is aborted`。要查已有的那一行时，先返回错误让事务回滚，再用外层的上下文查。其他数据库只撤销出错的这一条，按同样的写法处理就不用区分。
- 已有同样的行时想直接跳过，用 `clause.OnConflict{Columns: ..., DoNothing: true}`，按 `RowsAffected` 判断有没有插入。它不返回错误，PostgreSQL 的事务也能继续用。

## API 一览

| 调用 | 返回值 | 用途 |
| --- | --- | --- |
| `mdb.Register(name, driver)` | 无 | 注册驱动，空名、nil 驱动或重名时 panic |
| `cfg.Validate()` | `error` | 校验配置 |
| `mdb.New(ctx, cfg, opts...)` | `*Manager, error` | 创建管理器并打开配置中的池 |
| `mdb.IsDuplicatedKey(db, err)` | `bool` | 判断是不是撞上了主键或唯一索引 |
| `mdb.WithLogger(l)` | `Option` | 指定 SQL 日志接收者 |
| `mdb.WithGormConfig(fn)` | `Option` | 自定义每个池的 GORM 配置 |
| `m.Default()` | `*Connection, error` | 获取默认连接 |
| `m.MustDefault()` | `*Connection` | 获取默认连接，失败时 panic |
| `m.Groups()` | `[]string` | 已登记的分组名，升序 |
| `m.Conns(group)` | `[]string, error` | 分组中的连接名，升序 |
| `d.WithDB(ctx, db)` | `context.Context` | 绑定角色句柄 |
| `d.DB(ctx)` | `*gorm.DB, error` | 取当前会话或事务 |
| `d.Transaction(ctx, fn)` | `error` | 向回调传递事务上下文 |
| `m.Conn(group, name)` | `*Connection, error` | 获取已登记的连接 |
| `m.MustConn(group, name)` | `*Connection` | 获取必需的连接，失败时 panic |
| `m.AddConn(ctx, group, name, cfg)` | `*Connection, error` | 打开并登记一个独立池 |
| `m.AcquireConn(ctx, group, name, cfg)` | `*Connection, func(), error` | 按配置取池，使用完调用返回的释放函数 |
| `m.ResolveConn(ctx, group, lookup)` | `*Connection, func(), error` | 按查询结果取池，并发切换导致配置冲突时重查，用完释放 |
| `m.Ping(ctx)` | `error` | 检查按配置打开的池 |
| `m.Close()` | `error` | 关闭所有池 |
| `conn.DB()` | `*gorm.DB` | 获取共享的 GORM 根句柄 |
| `conn.Use(pinned, name)` | `*gorm.DB, error` | 在固定连接上切库 |
| `conn.WithDatabase(name)` | `ConnConfig, error` | 派生指定库的连接配置 |

## 测试

在仓库根目录执行单元测试和竞态检查。集成测试按驱动读取下表的环境变量，未配置的驱动会跳过。集成测试会创建并清理临时数据库或 schema，请使用独立的测试实例。

```bash
go test -race ./mdb/...
go test -race -tags integration -count=1 ./mdb/...
```

| 驱动 | 环境变量 | 测试账号需要的权限 |
| --- | --- | --- |
| MySQL | `DRUGOX_TEST_MYSQL_DSN` | 创建和删除数据库 |
| PostgreSQL | `DRUGOX_TEST_POSTGRES_DSN` | 创建和删除 schema |
| SQL Server | `DRUGOX_TEST_SQLSERVER_DSN` | 创建和删除数据库 |
| Oracle | `DRUGOX_TEST_ORACLE_DSN` | 创建和删除用户，在对应 schema 建表和读写 |

[示例测试](example_test.go)展示连接池的创建、派生和切库。[共用集成测试](internal/mdbtest/mdbtest.go)覆盖并发切库、写后读、事务回滚、派生独立池和插入冲突。
