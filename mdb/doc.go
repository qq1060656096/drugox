// Package mdb 按"分组 → 连接"管理数据库连接池（基于 gorm）：
// 每个连接一个连接池；配了 db_names 的连接可以用 Use 在同一个连接池上切换到不同的库（多租户），
// 运行时可以用 AddDatabase 注册新库，Targets 给迁移提供要处理的目标库列表。
//
// 驱动照 database/sql 的方式注册：驱动包在 init() 里调用 Register，本包不导入任何驱动，
// 由应用空导入，例如 MySQL：
//
//	import _ "github.com/qq1060656096/drugox/mdb/mysql"
//
// 内置的驱动包有 mdb/mysql、mdb/postgres、mdb/sqlserver、mdb/oracle、mdb/sqlite。
// 下文的"库"指 Use 能在一个连接上切换到的东西：MySQL、SQL Server 是库，PostgreSQL、Oracle 是 schema；
// SQLite 不能切换，只能当单库用。
//
// # 配置
//
//	database:
//	  default:                      # 分组名
//	    default:                    # 连接名
//	      driver: mysql
//	      dsn: "${DB_DEFAULT_DSN}"  # 带库名
//	      max_idle_conns: 10        # 最大空闲连接数
//	      max_open_conns: 100       # 最大打开连接数
//	      conn_max_lifetime: 3600   # 连接最大生命周期（秒）
//	      conn_max_idle_time: 600   # 连接最大空闲时间（秒），可选
//	  business:
//	    cluster_1:                  # 一个 MySQL 实例
//	      driver: mysql
//	      dsn: "${DB_CLUSTER1_DSN}" # 不带库名
//	      max_idle_conns: 100
//	      max_open_conns: 100
//	      conn_max_lifetime: 3600
//	      db_names: [test_data_1, test_data_2, test_data_3, test_data_5]
//
// 分组名、连接名只能是小写字母、数字、下划线。约定单库用 default 分组的 default 连接（database.default.default），
// 用 Default、MustDefault 取；其他分组、连接由使用者按需添加，如上面多租户用的 business；找不到分组或连接时直接报错，
// 也不会在找不到业务库时回落到别的分组。库名只能是字母、数字、下划线，最长 64，
// 同一分组内一个库名只能出现一次（不管在哪个连接上），这样 Use 只凭分组和库名就能找到连接。
// 数值不填或为 0 时使用 database/sql 的默认值：最多 2 个空闲连接，打开的连接数和连接寿命都不限制。
//
// 读写分离暂不支持，以后会在连接下面加 replicas（从库列表），分组和连接这两层不变。
//
// # 和 Drupal 的对应关系
//
//	Drupal                                     mdb
//	$databases['key']['target']                database.<分组名>.<连接名>
//	Database::getConnection()                  Manager.Default()，即 default 分组的 default 连接
//	Database::getConnection($target, $key)     Manager.Conn(group, name)
//	Database::setActiveConnection($key)        Manager.Use(ctx, group, database, fn)，只在回调期间生效
//	Database::addConnectionInfo()              Manager.AddDatabase(group, conn, database)
//
// # 单库用法
//
//	m, err := mdb.New(cfg, mdb.WithLogger(logger.Channel("database"))) // logger 是 *mlog.Logger
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//
//	db := m.MustDefault() // 即 default 分组的 default 连接；启动装配阶段取一次，之后复用
//	var u User
//	err = db.WithContext(ctx).First(&u, id).Error
//
// # 多租户用法
//
// 一个数据库实例上的所有租户库共用一个连接池（DSN 不带库名）。Use 从连接池借一个固定连接，
// 先执行驱动生成的切库语句（MySQL 是 USE `库名`），再在这个连接上调用回调，结束后归还连接：
//
//	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
//	defer cancel()
//	err := m.Use(ctx, "business", "test_data_1", func(tx *gorm.DB) error {
//		return tx.Transaction(func(tx *gorm.DB) error {
//			if err := tx.Create(&order).Error; err != nil {
//				return err
//			}
//			return tx.Model(&Stock{}).Where("id = ?", order.StockID).
//				Update("qty", gorm.Expr("qty - ?", order.Qty)).Error
//		})
//	})
//
// Use 只接受白名单里的库：配置的 db_names 和 AddDatabase 注册的库，其他库名返回 ErrDatabaseNotFound，
// 不会切库。切库语句由驱动生成并转义库名。每次借出都会先切库，不会因为连接"已经在这个库"而跳过。
// 租户 ID 到库名的映射由应用自己决定，本包不处理。
//
// 新租户开通后用 AddDatabase 登记它的库（本包不建库，也不检查库是否存在；驱动不支持切库时返回 ErrUseNotSupported）：
//
//	err := m.AddDatabase("business", "cluster_1", "test_data_6")
//
// # 回调里的规矩
//
// Use 期间回调独占一个连接，并且这个连接停在目标库上。回调里：
//
//   - 只用参数 tx 执行语句。用外层的 *gorm.DB（如 Conn 的返回值）会去连接池拿任意一个连接，
//     它可能停在别的租户库上。
//   - 可以正常使用 tx.Transaction(...)，事务就在这个固定连接上。
//   - 不要在 tx 上开 tx.Session(&gorm.Session{PrepareStmt: true})，它会离开固定连接。
//     全局开启 gorm.Config{PrepareStmt: true}（WithGormConfig）没有问题。
//   - 不要把 tx 带出回调（包括交给回调返回后还在运行的 goroutine），回调返回后再用会报 sql.ErrConnDone。
//   - 不要做慢操作（HTTP 调用、长时间计算等），连接被占着，别的请求只能排队。
//   - 不要修改会话状态：SET 会话变量、用户变量、临时表、LOCK TABLES 等会留在连接上，
//     带给下一个借到这个连接的使用者。归还前本包只保证下次借出时重新切库，不重置其他会话状态。
//   - 不要再调用 Use，见下一节。
//
// # 不要嵌套 Use
//
// 回调里再 Use（不管是另一个库还是同一个库）会再借一个连接：每层多占一个连接，
// 连接池小或并发高时所有请求互相等待，卡到 ctx 超时；ctx 没有截止时间就会永久卡住。
// 需要访问两个库时，先后调用两次 Use：
//
//	err := m.Use(ctx, "business", a, func(tx *gorm.DB) error { ... })
//	if err != nil {
//		return err
//	}
//	err = m.Use(ctx, "business", b, func(tx *gorm.DB) error { ... })
//
// Use 会在交给回调的 tx 的 ctx（tx.Statement.Context）里做标记，嵌套的 Use 收到带标记的 ctx 时
// 立即返回 ErrNestedUse。所以回调里往下传 ctx 时用 tx.Statement.Context，误嵌套能马上暴露。
// 但这个检测只能发现 ctx 来自回调的情况：回调里直接用外层的 ctx 调用 Use 发现不了，
// 仍然会多占一个连接。因此调用方要传带截止时间的 ctx。
//
// # 直接用连接池的风险
//
// 配了 db_names 的连接，Conn 照样可以拿到连接池，用不用 Use 由使用者决定。但切库是会话状态，
// 连接归还后不会自动恢复（MySQL 停在上一次 USE 的库上，PostgreSQL 的 search_path 停在上一次的 schema 上；
// SQL Server 例外，go-mssqldb 复用连接时会重置会话）：直接在连接池上执行不带库名的 SQL，可能读写到
// 任意一个租户库，结果取决于这个连接上一次被谁用过。开发环境只有一两个连接时可能"碰巧正确"，
// 上线后才串库。直接用这种连接池只适合和库无关的语句，例如健康检查 SELECT 1。
//
// # max_open_conns 建议
//
//   - 同一个实例的所有租户库共用一个连接池，max_open_conns 是整个实例的上限，不是每个库的上限。
//   - 显式配置为大于 0 的值。0 表示不限制，嵌套 Use 或慢回调会一直新建连接，直到撞上数据库的最大连接数。
//     Use 期间一个连接被独占，按"并发 Use 数 × 回调持有时间"估算。
//   - 正确使用（不嵌套）时，max_open_conns=1 也不会卡死、不会串库，只是排队。
//   - max_idle_conns 建议接近 max_open_conns，否则高并发下归还的连接会被关掉再重建。
//
// 切库方案用集成测试在 MySQL 9.7 + go-sql-driver/mysql、PostgreSQL 18 + pgx、SQL Server 2022 + go-mssqldb
// 上验证过；Oracle 的集成测试没有在真实数据库上跑过。MariaDB、其他版本，以及 ProxySQL、PgBouncer 等
// 会复用或多路复用后端连接的中间件下没有验证。
//
// # 迁移
//
// Targets 返回一个分组里要处理的目标库：注册了库的连接每个库一个目标，没有注册库的连接一个目标
// （Database 为空，表示 DSN 自带的库）。TargetDSN 返回直接连到目标库的 DSN，迁移用它单独建连接，
// 不经过 Use：
//
//	targets, err := m.Targets("business")
//	for _, t := range targets {
//		dsn, err := m.TargetDSN(t)
//		// ...
//	}
//
// # 编写驱动
//
// 驱动实现 Driver 接口：Dialector 创建 gorm 的 Dialector，DSNWithDatabase 生成选好库的 DSN，
// UseStatement 生成切库语句并负责转义库名，库不存在时这条语句要执行失败。Validate 和 AddDatabase
// 也会调用 UseStatement 检查库名，不支持切库的驱动返回 ErrUseNotSupported。在驱动包的 init() 里注册：
//
//	func init() {
//		mdb.Register("mysql", Driver{})
//	}
//
// 名字重复或驱动为 nil 时 Register 会 panic，同 database/sql.Register。
package mdb
