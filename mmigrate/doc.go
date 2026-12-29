// Package mmigrate 按分组执行原生 SQL 迁移：按序号只能往前执行，没有回退。
//
// 迁移放在项目的一个迁移目录里，每个子目录是 database 配置里的一个分组，每个分组一条序号线，
// 各模块的迁移按建的先后排在同一条线上。执行时找到这个分组的所有目标库（按 mdb.Manager.Conns 列出连接）：
// 用 WithDatabases 指定了库的连接对每个库各执行一遍，没登记库的连接执行 DSN 自带的库。
// 迁移直接在 mdb 的连接上执行（用 GORM Connection 固定会话），不另开连接，不依赖其他迁移工具。
// 本包只提供库函数；drugox 应用里由 app.Options.Migrations 提供迁移目录，用 app 的 migrate up、migrate status 命令执行。
//
// # 目录和文件名
//
//	migrations/
//	├── embed.go
//	├── default/
//	│   ├── 000001_20261210_create_users.user._.sql
//	│   ├── 000002_20261211_create_order_settings.order.mysql.sql
//	│   ├── 000002_20261211_create_order_settings.order.postgres.sql
//	│   └── 000003_20261212_add_order_settings_note.order._.sql
//	└── business/
//	    └── 000001_20261210_create_orders.order._.sql
//
// 子目录名就是分组名，单库约定用 default 分组，多租户的分组名由使用者决定（如 business）；
// 迁移目录根目录下的文件（如 embed.go）忽略。通常用 embed 把迁移嵌入程序：
//
//	// migrations/embed.go
//	package migrations
//
//	//go:embed */*.sql
//	var FS embed.FS
//
//	m := mmigrate.New(dbManager, migrations.FS)
//
// 迁移文件名是 <序号>_<日期>_<名字>.<模块>.<驱动>.sql，分组目录里只能放迁移文件，ParseFile 解析各部分：
//
//   - 序号是 6 位数字，每个分组从 000001 开始连续编号，决定执行顺序。
//   - 日期是建文件那天的本地日期 YYYYMMDD，只用来看文件是哪天建的。
//   - 名字说明这个迁移做什么，只能是小写字母、数字、下划线。
//   - 模块说明这个迁移属于哪个模块，只是标签：写进记录表和日志，不影响执行顺序，也不要求模块已注册
//     （模块删了、改名了，它的旧迁移照样要能读）。一个迁移改了几个模块的表时，写主要负责的那个模块。
//   - 驱动是这个文件给哪种数据库用，所有数据库通用时写 _（Generic），见「按数据库分文件」。
//
// # 按数据库分文件
//
// 迁移文件写原生 SQL。支持哪种数据库就写哪种数据库的文件 .<驱动>.sql；各数据库写法相同的，写一个通用的
// ._.sql。驱动名是 gorm 的 Dialector.Name()，和 mdb 配置里的 driver 相同：mysql、postgres、sqlserver、
// oracle、sqlite。执行到某个库时，先找 .<驱动>.sql，没有就用通用的 ._.sql，两个都没有就说明这个迁移
// 不支持这种数据库，返回 ErrUnsupportedDriver。同一个序号的各个文件日期、名字和模块必须相同，只有驱动不同。
//
// Create 取分组目录里的最大序号加 1、用 now 的日期生成空文件；传了驱动名时每种数据库一个文件，驱动名里可以有 _：
//
//	paths, err := mmigrate.Create("migrations/default", "order", "create_order_settings", time.Now(), "mysql", "postgres")
//
// # 一个文件里的多条语句
//
// 迁移文件按行拆成单条语句再逐条执行，所以 MySQL 的 DSN 不用开 multiStatements：
// 一行去掉行尾的 -- 注释后以分号结尾，一条语句就到这一行结束。不看分号是不是在字符串里，所以一行只写一条语句；
// 存储过程、触发器、函数这类本身带分号的语句，用指令标出整块，原样执行：
//
//	-- +mmigrate StatementBegin
//	CREATE TRIGGER orders_note BEFORE INSERT ON orders
//	FOR EACH ROW
//	BEGIN
//	  SET NEW.note = '';
//	END;
//	-- +mmigrate StatementEnd
//
// 单独一行写 -- +mmigrate NoTransaction 时，这个文件不放进事务，用于 PostgreSQL 的 CREATE INDEX CONCURRENTLY
// 等不能在事务里执行的语句。不支持 SQL Server 的 GO，用 StatementBegin/End 代替。
//
// Oracle 上存储过程、触发器、包编译有错时报 ORA-24344，不写记录；有错的对象已经建出来，所以用 CREATE OR REPLACE 写。
//
// # 检查
//
// 每次操作（包括 Status）开始时、还没连数据库就检查所有选中的迁移，有问题就返回错误，一个库都不动：
// 文件名不对、序号重复或不连续、驱动名不认识（如 .postgresql.sql）、指令写错（ErrInvalidMigration）；
// 某个目标库的数据库不支持（ErrUnsupportedDriver）。文件名在读迁移目录时检查，没选中的分组也检查。
// Check 不连数据库做除驱动支持以外的检查，适合写进单元测试。
// 两个分支各加了同一个序号的迁移，合并后会报 duplicate version，把后合并的那个改成下一个序号即可，日期不用改。
// 还没合进主干的迁移不要在共享的库（测试、预发环境）上执行：改了序号后，那个库里这个序号记的是别的迁移，
// Up 报 ErrMismatch。
//
// # 只能往前
//
// 没有回退：已经执行过的迁移不改、不删、不重新编号，要撤销某个改动就新增一个迁移。
// 删掉旧文件会让序号不连续，直接报错。每次 Up 先核对执行过的迁移和现在的文件：序号换成了别的迁移（日期、名字、
// 模块不同），或者语句改过，都返回 ErrMismatch，这个库一个迁移都不执行；Status 把同样的错误放在 Mismatch 里。
// 只改 -- 注释、空行、行尾的空白和换行符不算改过。这时恢复原来的文件，把改动写成新的迁移；确实要改已执行的文件、
// 也确认各个库的表都对得上时，把记录里的 checksum 改成 NULL，就不再核对这一个的内容。
//
// # 记录表
//
// 每个目标库一张记录表 mmigrate_applied，每执行完一个迁移插入一行（分组、序号、模块、日期_名字、语句的校验值、执行时间），只插入不更新。
// 记录表在第一次 Up 时由 gorm 按方言建好；Status 只读，不建表。早先建的表没有校验值这一列，Up 时加上，
// 以前的记录没有校验值，只核对日期、名字和模块。
// 一个分组在一个库上执行到哪个序号只看它的记录里最大的序号，比它大的迁移就是待执行的。
// 两个分组的目标可以是同一个库（如业务库和队列库配成同一个）：它们共用这张表，各看各的记录。
// 记录按分组名找：给分组改名时把记录表里的 group_name 也改成新名字，否则这个分组的迁移会被当成都没执行过。
//
// 早先的版本把记录放在不分组的 mmigrate_history 里。库里有它、新的记录表还是空的时，第一次 Up 把它的记录
// 记到当时执行的分组名下，那张表留着不动；Status 在这之前按那张表算进度。只搬这一次：之后又退回早先的版本执行过迁移，
// 再升级时 Up 返回 ErrLegacyRecords，不把它们再执行一遍。
//
// 最大序号比文件多（数据库比代码新，如滚动发布时还在运行的旧实例）时，Up 跳过这个库并记一条 warn，不报错；
// 文件里还有的那些照样核对。
//
// # 执行过程
//
// 在每个目标库上借一个固定连接，按序号执行还没执行的迁移。不加锁：多个进程同时 Up 同一个库会互相冲突，
// 只从一个地方执行迁移，如部署时单独跑一次，不要在每个副本启动时执行。
//
// PostgreSQL、SQLite、SQL Server 的 DDL 能放进事务：每个迁移文件和它的记录在一个事务里执行，失败时整个回滚。
// MySQL、Oracle 的 DDL 会自动提交，逐条执行：失败时前面执行过的语句已经生效、记录不插入，
// 先根据错误手工修好数据库，再改好迁移文件重新 Up，会从失败的那个迁移接着执行。写了 NoTransaction 的文件在哪种数据库上都是这样。
//
// 迁移在业务连接上执行，DSN 里的超时设置（如 MySQL 的 readTimeout）也会作用到迁移上，
// 给大表加列这类慢的 DDL 要留够时间。库（PostgreSQL、Oracle 是 schema）必须事先存在，本包不建库。
//
// # 执行顺序
//
// 按分组名排序 → 每个分组的目标库（按连接名、库名排序）→ 每个目标库按序号执行这个分组的迁移。
// 出错就停下并返回错误，错误里带数据库、分组、连接、库、序号、文件名和第几条语句，不再处理后面的迁移和目标库。
// 每执行完一个迁移记一条 info 日志。Filter 可以按分组、连接、库缩小范围：
//
//	m := mmigrate.New(dbManager, migrations.FS, mmigrate.WithLogger(logger))
//	err := m.Up(ctx, mmigrate.Filter{})                                       // 全部
//	err = m.Up(ctx, mmigrate.Filter{Group: "business", Database: "tenant_2"}) // 只处理一个租户库
//	statuses, err := m.Status(ctx, mmigrate.Filter{Group: "business"})
//
// 某个库读不到时 Status 把原因放在它的 Err 里，其他库照样列出。mdb.New 要打开配置里的所有库；有的库可能连不上时，
// 逐个用 AddConn 打开，打不开的用 WithUnavailable 登记，migrate 命令就是这样做的。
//
// ctx 取消后不再开始新的迁移，正在执行的那个照常执行完、记进记录表，然后返回 ctx 的错误。
//
// # 没有配置的分组
//
// 迁移目录有 business/ 目录、但配置里没有 business 分组时，跳过这个目录并记一条 warn，
// 不报错，也不会改去别的分组（如 default）执行。
package mmigrate
