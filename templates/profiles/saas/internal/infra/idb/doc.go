// Package idb 是分租户的模块访问数据库的入口：按 ctx 里的租户选库。
//
// 数据库有两种。公共库只有一个，是配置里的 database.default.default，也就是应用的默认库 a.DB.MustDefault()，
// 租户、账号这些表在里面，迁移在 migrations/default/。业务库有好几个、结构都一样，在 database.business 分组里，
// 一个业务库里放好几家租户，迁移在 migrations/business/，对每个业务库各执行一遍。
// 租户在哪个业务库记在公共库的 tenant.db_name，本包查到它再切到那个库。
//
// 经过本包的模块在自己的 data 包里用常量 Tenancy 声明数据怎么按租户分开：
//
//	NoTenant      不分租户：表在公共库里，所有租户看到同一份。
//	TenantRows    表在公共库里，用 tenant_id 列区分租户。登录前后都要用、要跨业务库查的数据用它，如账号。
//	TenantShards  表在业务库里，每个业务库各有一张，也用 tenant_id 列区分租户。
//	              会随租户变多、变大的业务数据用它，如商品：一个业务库放不下时再加一个。
//
// # 选库与释放
//
// HTTP 入口在鉴权前挂 idb.Middleware(a.DB)，命令、任务和消费者用 idb.WithManager(ctx, a.DB)。
// 入口只传管理器。服务选择 Public 或 Business，biz 透传返回的 ctx，仓储每次用
// idb.Public.DB(ctx) 或 idb.Business.DB(ctx) 取库。没有绑定或已经归还时返回 ErrScopeNotFound。
//
//	ctx, release, err := idb.Business.WithDB(ctx)
//	if err != nil {
//		return err
//	}
//	defer release()
//	return s.uc.DeleteGoods(ctx, id)
//
// 单库用 release。同时借公共库和业务库时，按角色命名，每次借用成功后立即安排归还。
//
//	ctx, releasePublic, err := idb.Public.WithDB(ctx)
//	if err != nil {
//		return err
//	}
//	defer releasePublic()
//
//	ctx, releaseBusiness, err := idb.Business.WithDB(ctx)
//	if err != nil {
//		return err
//	}
//	defer releaseBusiness()
//
// WithDB 绑定固定连接，父上下文保持原样。平台任务可用 Business.WithDBName(ctx, "shop_biz_01")
// 直接选配置里的库，不查租户表，也不切换租户身份。库名只从可信配置取，不接受客户端指定的库名。
// 两种方法都由借用方归还连接，请求结束不会代为释放。重复绑定同一库时复用原绑定，
// 内层 release 不归还外层的连接。换库或换租户时从未绑定业务库的父上下文重新派生。
// 循环里逐个处理租户时用 Business.Use(ctx, fn)，每轮结束归还本轮借的连接。
//
// Use 和 Transaction 只在回调期间借库，向下传回调收到的 ctx。单独调用 Public.Use 时，
// 事务开始前通过连接池执行查询，不独占连接。需要固定公共库连接时先用 Public.WithDB。
// 归还前关闭查询结果并结束事务。不要把绑定后的 ctx 或句柄交给其他协程，并发任务各自借库。
//
// # 事务
//
//	return idb.Business.Transaction(ctx, func(tx context.Context) error {
//		return s.uc.DeleteGoods(tx, id)
//	})
//
// Transaction 按需选库，回调返回错误或 panic 时回滚。外层已经绑定时，DB(ctx) 和 DB(tx)
// 在回调期间都取到这个事务，结束后外层恢复普通会话，事务上下文不能再用。不要嵌套 Transaction。
// 一个事务只管一个库。公共库事务里还要访问业务库时，在开启事务前先选好业务库。
//
// 也可以从已绑定的库直接开启 GORM 事务，仓储用原 ctx 取库就能加入同一个底层事务：
//
//	db, err := idb.Business.DB(ctx)
//	if err != nil {
//		return err
//	}
//	return db.Transaction(func(tx *gorm.DB) error {
//		return s.uc.DeleteGoods(ctx, id)
//	})
//
// db.Begin() 也一样，调用方检查 tx.Error，负责提交或回滚。需要在事务结束后让子上下文失效时，
// 用 txCtx, err := idb.Business.WithTx(ctx, tx)，只接受本次绑定开启的事务。
// GORM 可能复制会话，带超时的派生上下文也会得到新会话，底层事务相同。不要用事务开始前缓存的
// 普通句柄执行事务内的读写。原生事务里的写入冲突见 Recheck。
//
// # 过滤 tenant_id 是模块自己的事
//
// 本包只选库，不替查询加条件。TenantShards 选好了业务库，里面还是有好几家租户的行，和 TenantRows 一样要按
// tenant_id 过滤，漏了就会读到、改到别家的数据。所以分租户的模块在 data 包里写一个函数 rows，每条读写都从它开始：
//
//	// rows 返回在 db 上读写表 goods 里 ctx 的租户的行的查询，本模块的读写都从它开始。
//	func rows(db *gorm.DB) *gorm.DB {
//		q := db.Model(&record{})
//		id, err := idb.TenantID(db.Statement.Context)
//		if err != nil {
//			_ = q.AddError(err)
//			return q
//		}
//		return q.Where("tenant_id = ?", id)
//	}
//
// 新建时用 TenantID 取租户，填进 tenant_id 列。Join、原生 SQL 也从 rows 开始，或者自己带上 tenant_id 的条件。
//
// # 租户从哪来
//
// 租户由鉴权中间件从登录后的 token 里取出来，用 mtenant.WithID 放进 ctx；不从请求头来，客户端填什么都不算。
// 租户是表 tenant 的自增主键，正整数。本包不检查租户停没停用、到没到期，那也是鉴权的事。
//
// 认不出租户时返回 ErrUnknownTenant，租户的业务库没写进本进程的配置时返回 ErrDatabaseNotConfigured，
// 都不会落到别的库。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
//
// # 把模块改成放在业务库里
//
// go tool drugox module new 生成的模块不分租户：表在公共库里，Boot 把 a.DB.MustDefault() 交给 data.NewData，
// 接口不用登录就能调。要把它的表放进业务库，照下面逐个文件改，改完的样子就是本项目的 goods 模块（internal/module/goods）。
// 最好在模块刚生成、迁移还没执行时改。只消费消息的模块（--consume）没有表，不用改。
//
// 下面以 go tool drugox module new product 生成的模块为例，没写目录的文件都在 internal/module/product/ 下；别的模块把
// product、Product、products 换成自己的名字。<项目> 是 go.mod 里的模块路径，“import 加 idb”加的是
// "<项目>/internal/infra/idb"。带 --with-queue、--with-job 生成的模块多出来的几处写在第 7 步。
// 代码里的注释（如 data/doc.go、module.go 的包文档说的默认库）跟着改，下面不一一列出。
//
// 第 1 步，迁移：文件从 migrations/default/ 移到 migrations/business/，序号改成接在 business 分组已有迁移的后面，
// 文件名的其余部分不变，如 migrations/default/000006_<日期>_create_products.product.sqlite.sql 改成
// migrations/business/000002_<日期>_create_products.product.sqlite.sql。每个分组的序号要连续：
// 模块的迁移是 migrations/default/ 里最后一个时移最省事；后面还有别的迁移时，那些迁移的序号跟着往前改。
//
// 再加上 tenant_id 列和以它开头的索引，有唯一索引时也要以 tenant_id 开头。SQLite 的改成这样：
//
//	CREATE TABLE products (
//	    id          INTEGER PRIMARY KEY AUTOINCREMENT,  -- 记录 ID
//	    tenant_id   INTEGER  NOT NULL,                   -- 租户 ID，对应公共库的 tenant.tenant_id
//	    name        TEXT     NOT NULL,                   -- 名称，最长 100 个字符（由 biz 校验）
//	    ...
//	);
//
//	CREATE INDEX idx_products_status ON products (status);
//	CREATE INDEX idx_products_tenant ON products (tenant_id, id);
//
// 别的数据库里这一列的类型，MySQL 是 BIGINT UNSIGNED，PostgreSQL、SQL Server 是 BIGINT，Oracle 是 NUMBER(19)，都不能为空，
// 见 migrations/business/ 里 goods 的迁移。
//
// 已经在公共库执行过的迁移不要移、不要改：用 go tool drugox migrate new product create_products --group business
// 在业务库另外建表，数据自己搬。
//
// 第 2 步，data/data.go 里保留 now，删掉 Data、NewData 和 gorm 的 import。导入 idb 并声明分租户方式。
//
//	// Tenancy 表示本模块的数据放在业务库，库内按 tenant_id 区分租户。
//	const Tenancy = idb.TenantShards
//
// 第 3 步，data/product.go 导入 idb。record 加上租户字段。
//
//	TenantID uint64
//
// 加上函数 rows，除了新建，对这张表的每条读写都从它开始：
//
//	// rows 返回在 db 上读写表 products 里 ctx 的租户的行的查询，除了新建，本模块的读写都从它开始。
//	// 取不到租户时查询带着错误，不会执行。
//	func rows(db *gorm.DB) *gorm.DB {
//		q := db.Model(&record{})
//		id, err := idb.TenantID(db.Statement.Context)
//		if err != nil {
//			_ = q.AddError(err)
//			return q
//		}
//		return q.Where("tenant_id = ?", id)
//	}
//
// 仓储不保存数据库。去掉 productRepo 的 data 字段和构造函数的参数。
//
//	type productRepo struct{}
//
//	// NewProductRepo 创建商品仓储。
//	func NewProductRepo() biz.ProductRepo { return &productRepo{} }
//
// 每个仓储方法先从 ctx 取业务库。删掉原先的 db := r.data.db.WithContext(ctx)，其他用到
// r.data.db.WithContext(ctx) 的地方直接用 db。下面的错误返回值适用于 Save、Update、FindByID，
// 在 List 里用 return nil, 0, err，在 Delete 里用 return err。
//
//	db, err := idb.Business.DB(ctx)
//	if err != nil {
//		return nil, err
//	}
//
// Save 在 db.Create(&rec) 前填上租户 ID。
//
//	rec.TenantID, err = idb.TenantID(ctx)
//	if err != nil {
//		return nil, err
//	}
//
// 其余读写都要按租户过滤。
//
//   - Update 的 err := db.Model(&record{}) 换成 err = rows(db)，更新后仍用 find(db, p.ID) 读回。
//   - FindByID 用 find(db, id)。find 里用 rows(db).First(&rec, id)。
//   - List 统计行数用 rows(db).Count(&total)，分页从 rows(db).Order("id DESC") 开始。
//   - Delete 用 rows(db).Delete(&record{}, id)。
//
// 第 4 步，service/product.go 和 module.go：都要 import "<项目>/internal/infra/idb"。
// 服务构造函数保持不变。以 GetProduct 为例，先借库，再把派生的 ctx 传给用例：
//
//	ctx, release, err := idb.Business.WithDB(ctx)
//	if err != nil {
//		return nil, err
//	}
//	defer release()
//	p, err := s.uc.GetProduct(ctx, id)
//	if err != nil {
//		return nil, err
//	}
//
// CreateProduct 和 ListProduct 同样处理。UpdateProduct 要更新再读回，用 idb.Business.Transaction，
// 在回调外声明结果变量，回调内赋值并返回错误，提交成功后再用结果。照 goods 的 UpdateGoods 写。
// DeleteProduct 只返回错误，直接用 idb.Business.Use：
//
//	return idb.Business.Use(ctx, func(ctx context.Context) error {
//	    return s.uc.DeleteProduct(ctx, id)
//	})
//
// module.go 还要 import "net/http" 和 "<项目>/internal/module/oauth"。接口要登录才能用，租户由登录的中间件
// 从 token 里取出来，所以依赖 oauth 模块，把
//
//	Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
//
// 换成
//
//	Requires:     []string{"oauth"}, // 这些模块在 main.go 里要注册在前面
//
// 在 var svc *service.ProductService 后面加一行：
//
//	var requireLogin func(http.Handler) http.Handler
//
// Boot 里把
//
//	d := data.NewData(a.DB.MustDefault())
//
// 换成
//
//	mw, err := oauth.RequireLogin(a)
//	if err != nil {
//		return err
//	}
//	requireLogin = mw
//
// 把 data.NewProductRepo(d) 换成 data.NewProductRepo()。
//
// Routes 里先传入数据库管理器，再挂登录中间件，最后注册路由。中间件只管这个模块自己的接口：
//
//	Routes: func(r chi.Router, a *app.App) {
//		r.Use(idb.Middleware(a.DB))
//		r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录
//		entry.NewHTTP(svc).Routes(r)
//	},
//
// 第 5 步，命令行：执行命令时没有登录，ctx 里没有租户，读写业务库都返回 ErrUnknownTenant。goods 没有命令行，
// 照它去掉：删掉 entry/cmd.go、entry/cmd_test.go，和 module.go 的 Commands、不再用到的 import "github.com/spf13/cobra"。
// entry/http_test.go 用到 cmd_test.go 里的变量 seed，把它挪过去；最后执行 go run ./cmd/app lang extract --prune，
// 删掉命令行的译文（make lang 不删不再使用的译文）。
// entry/http.go 不用改：过了登录的请求都有租户。
//
// 第 6 步，data/product_test.go 的 import 里把 "<项目>/internal/infra/idbtest" 换成 "<项目>/internal/infra/idb/idbtest"，
// 再加 "context"。用下面的写法替换测试开头的建库、创建仓储和 ctx，
// 把原来读写仓储的代码放到回调里。
//
//	dbs := idbtest.Open(t)
//	idbtest.Seed(t, dbs) // 1、2 号租户在 shop_biz_01，3 号在 shop_biz_02
//	repo := NewProductRepo()
//	idbtest.Business(t, dbs, 1, func(ctx context.Context) {
//		// 在这里用 repo 读写 1 号租户的商品。
//	})
//
// 再照 internal/module/goods/data/goods_test.go 补测试。TestTenantIsolation 检查其他租户看不到、改不了、删不掉这家的行。
// TestUnknownTenant 检查认不出租户时无法进入业务库作用域，TestMissingScope 检查仓储在漏传作用域时返回错误。
// 内存仓储测试里，service 用 idb.WithMemoryRepositories(t.Context())，entry 的路由挂 idbtest.MemoryMiddleware。
// biz 的测试不用改。
//
// 接口有没有漏挂登录，由 internal/module/goods/module_test.go 的 TestRoutesRequireLogin 检查：
// 把 product.Module() 加进那个文件 newFixture 里的 modules，它的每个接口也会不带 token 试一遍。带 --with-queue 的模块
// 启动要有队列，不能直接加进去。
//
// 第 7 步，带 --with-queue、--with-job 的模块才有。清理和消费消息时访问业务库，同样由 service
// 用 idb.Business.Use 包住数据库操作，发消息放到回调返回后。批量清理时要控制每次调用的工作量，避免长时间占用连接。
//
// entry/consumer.go：入口先用 idb.WithManager(ctx, a.DB) 传入管理器。import 加 idb。新建事件带着发送时的租户，消费者处理时 ctx 里是同一个租户。认不出租户的消息
// 再试也不会成功，直接进死信，consumeError 里把
//
//	if errors.Is(err, biz.ErrNotFound) {
//
// 换成
//
//	if errors.Is(err, biz.ErrNotFound) || errors.Is(err, idb.ErrUnknownTenant) {
//
// data/product.go 的 PurgeInactive 和其他仓储方法一样，先用 idb.Business.DB(ctx) 取库，
// 出错时 return 0, err。把 inactive 里的 db.Model(&record{}) 换成 rows(db)，查和删都要按租户过滤。
//
// module.go 的 Jobs：任务执行时 ctx 里没有租户，本包也没有逐个租户执行的方法。在 Run 里查出分了业务库的租户，
// 一个个用 mtenant.WithID 放进 ctx 再调用 service。一家出错时接着执行后面的租户，最后把错误一起返回；
// import 加 "fmt"、"strconv" 和 "github.com/qq1060656096/drugox/mtenant"：
//
//	Run: func(ctx context.Context) error {
//		ctx = idb.WithManager(ctx, a.DB)
//		var ids []uint64
//		err := a.DB.MustDefault().WithContext(ctx).Table("tenant").
//			Where("db_name IS NOT NULL").Order("tenant_id").Pluck("tenant_id", &ids).Error
//		if err != nil {
//			return err
//		}
//		var errs []error
//		for _, id := range ids {
//			ctx := mtenant.WithID(ctx, strconv.FormatUint(id, 10))
//			out, err := svc.PurgeInactiveProducts(ctx)
//			if err != nil {
//				errs = append(errs, fmt.Errorf("tenant %d: %w", id, err))
//				continue
//			}
//			a.Log.Channel("product").InfoContext(ctx, "inactive records purged", mtenant.Key, id, "count", out.Deleted)
//		}
//		return errors.Join(errs...)
//	},
//
// data/product_test.go 的 TestRepoPurgeInactive 里直接改库的那一句，把 db.WithContext(ctx) 换成
// dbs.MustConn(idb.BusinessGroup, "shop_biz_01").WithContext(ctx)，1 号租户的行在这个库里。
//
// 改完执行 make check，再执行 make init 给每个业务库建表。
//
// 表要留在公共库、只按 tenant_id 分租户（TenantRows）时，也照上面改：Tenancy 写成 idb.TenantRows；
// 迁移留在 migrations/default/，只加 tenant_id 列和索引。样子是 account 模块（internal/module/account/data）。服务和仓储用 idb.Public，测试用 idbtest.Public，在回调里用 mtenant.WithID 给 ctx 加上租户。
package idb

import "errors"

// 数据库配置里的分组，也是项目 migrations/ 下的目录名。
const (
	// Group 是公共库所在的分组，即配置里的 database.default，库是它的 default 连接。
	Group = "default"
	// BusinessGroup 是业务库所在的分组，即配置里的 database.business。
	BusinessGroup = "business"
)

var (
	// ErrUnknownTenant 表示用不了 ctx 里的租户：没有租户（同时包装 mtenant.ErrNotFound）、
	// 不是正整数（同时包装 mtenant.ErrInvalidID）、租户表里没有这一行，或者还没给它分业务库（db_name 是空的）。
	// 后两种只有 TenantShards 会查出来。
	ErrUnknownTenant = errors.New("idb: unknown tenant")
	// ErrDatabaseNotConfigured 表示租户记的业务库不在本进程的配置 database.business 里，错误里带着库名。
	// 租户没有问题，是部署漏了配置，或者加了业务库后这个进程还没重启，所以和 ErrUnknownTenant 分开。
	ErrDatabaseNotConfigured = errors.New("idb: business database not configured")
)
