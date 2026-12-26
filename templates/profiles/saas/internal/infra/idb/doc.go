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
// 模块在 Boot 里用 New(a.DB, data.Tenancy) 创建 DB，仓储的读写放进它的 Use、Transaction 的回调。
//
// # 过滤 tenant_id 是模块自己的事
//
// 本包只选库，不替查询加条件。TenantShards 选好了业务库，里面还是有好几家租户的行，和 TenantRows 一样要按
// tenant_id 过滤，漏了就会读到、改到别家的数据。所以分租户的模块在 data 包里写一个函数 rows，每条读写都从它开始：
//
//	// rows 返回在 tx 上读写表 goods 里 ctx 的租户的行的查询，本模块的读写都从它开始。
//	func rows(tx *gorm.DB) *gorm.DB {
//		q := tx.Model(&record{})
//		id, err := idb.TenantID(tx.Statement.Context)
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
// 第 2 步，data/data.go：import 加 "context" 和 idb；在 type Data struct 前面加上常量 Tenancy 和接口 DB：
//
//	// Tenancy 是本模块的数据按租户分开的方式：表在当前租户所在的业务库里，同一个库里再按 tenant_id 列区分租户。
//	const Tenancy = idb.TenantShards
//
//	// DB 是业务库，模块里是 idb.New(a.DB, Tenancy)。
//	type DB interface {
//		Use(ctx context.Context, fn func(tx *gorm.DB) error) error
//		Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
//	}
//
// 再把 Data 的字段 db 和 NewData 的参数 db 的类型从 *gorm.DB 换成 DB：
//
//	type Data struct {
//		db DB
//	}
//
//	func NewData(db DB) *Data {
//
// 第 3 步，data/product.go：import 加 idb，record 加一个字段：
//
//	TenantID uint64
//
// 加上函数 rows，除了新建，对这张表的每条读写都从它开始：
//
//	// rows 返回在 tx 上读写表 products 里 ctx 的租户的行的查询，除了新建，本模块的读写都从它开始。
//	// 取不到租户时查询带着错误，不会执行。
//	func rows(tx *gorm.DB) *gorm.DB {
//		q := tx.Model(&record{})
//		id, err := idb.TenantID(tx.Statement.Context)
//		if err != nil {
//			_ = q.AddError(err)
//			return q
//		}
//		return q.Where("tenant_id = ?", id)
//	}
//
// r.data.db 不再是 *gorm.DB，没有 WithContext：每个方法的读写放进 r.data.db.Use 的回调，几条语句要在一个事务里时用
// r.data.db.Transaction。回调里只用 tx，回调外面要用的结果先在外面声明。逐个方法改。
//
// Save 新建时填上 tenant_id。把
//
//	if err := r.data.db.WithContext(ctx).Create(&rec).Error; err != nil {
//
// 换成
//
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		tenantID, err := idb.TenantID(tx.Statement.Context)
//		if err != nil {
//			return err
//		}
//		rec.TenantID = tenantID
//		return tx.Create(&rec).Error
//	})
//	if err != nil {
//
// Update，从 db := r.data.db.WithContext(ctx) 到 rec, err := find(db, p.ID) 这一段（后面的 if err != nil 不动）换成
//
//	var rec record
//	err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
//		// 用 map 只更新这几列；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
//		err := rows(tx).Where("id = ?", p.ID).Updates(map[string]any{
//			"name":        p.Name,
//			"description": p.Description,
//			"status":      p.Status,
//			"updated_at":  now(),
//		}).Error
//		if err != nil {
//			return fmt.Errorf("product: update %d: %w", p.ID, err)
//		}
//		// 读回整行，补上 CreatedAt，也用它判断记录是否存在：
//		// MySQL 默认只统计值真正变了的行，RowsAffected 为 0 不一定是不存在
//		rec, err = find(tx, p.ID)
//		return err
//	})
//
// FindByID，把
//
//	rec, err := find(r.data.db.WithContext(ctx), id)
//
// 换成
//
//	var rec record
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		var err error
//		rec, err = find(tx, id)
//		return err
//	})
//
// List，从 db := r.data.db.WithContext(ctx) 到 items := make([]*biz.Product, len(recs)) 的前一行这一段换成
//
//	var total int64
//	var recs []record
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		if err := rows(tx).Count(&total).Error; err != nil {
//			return fmt.Errorf("product: count: %w", err)
//		}
//		if err := rows(tx).Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
//			return fmt.Errorf("product: list: %w", err)
//		}
//		return nil
//	})
//	if err != nil {
//		return nil, 0, err
//	}
//
// Delete，从 res := r.data.db.WithContext(ctx).Delete(&record{}, id) 到最后的 return nil 这一段换成
//
//	return r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		res := rows(tx).Delete(&record{}, id)
//		if res.Error != nil {
//			return fmt.Errorf("product: delete %d: %w", id, res.Error)
//		}
//		if res.RowsAffected == 0 {
//			return biz.ErrNotFound
//		}
//		return nil
//	})
//
// find，把 db.First(&rec, id) 换成 rows(db).First(&rec, id)。
//
// 第 4 步，module.go：import 加 "net/http"、idb 和 "<项目>/internal/module/oauth"。接口要登录才能用，租户由登录的中间件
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
//	d := data.NewData(idb.New(a.DB, data.Tenancy))
//
// Routes 里先挂中间件，再注册路由。它只管这个模块自己的接口：
//
//	Routes: func(r chi.Router, _ *app.App) {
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
// 第 6 步，测试 data/product_test.go：import 的 "<项目>/internal/infra/idbtest" 换成 "<项目>/internal/infra/idb/idbtest"
// （两个包同名，后一个建一个公共库和两个业务库），再加 idb。每个测试开头的
//
//	_, db := idbtest.Open(t)
//	repo := NewProductRepo(NewData(db))
//	ctx := t.Context()
//
// 换成
//
//	dbs := idbtest.Open(t)
//	idbtest.Seed(t, dbs) // 1、2 号租户在 shop_biz_01，3 号在 shop_biz_02
//	repo := NewProductRepo(NewData(idb.New(dbs, Tenancy)))
//	ctx := idbtest.Context(t, 1)
//
// 再照 internal/module/goods/data/goods_test.go 补两个测试：TestTenantIsolation 检查同一个业务库、别的业务库里的租户
// 都读不到、改不了、删不掉这家的行；TestUnknownTenant 检查没有租户时每个方法都返回 ErrUnknownTenant。
// entry、service、biz 的测试用内存里的仓储，除了第 5 步说的不用改。
//
// 接口有没有漏挂登录，由 internal/module/goods/module_test.go 的 TestRoutesRequireLogin 检查：
// 把 product.Module() 加进那个文件 newFixture 里的 modules，它的每个接口也会不带 token 试一遍。带 --with-queue 的模块
// 启动要有队列，不能直接加进去。
//
// 第 7 步，带 --with-queue、--with-job 的模块才有。
//
// entry/consumer.go：import 加 idb。新建事件带着发送时的租户，消费者处理时 ctx 里是同一个租户。认不出租户的消息
// 再试也不会成功，直接进死信，consumeError 里把
//
//	if errors.Is(err, biz.ErrNotFound) {
//
// 换成
//
//	if errors.Is(err, biz.ErrNotFound) || errors.Is(err, idb.ErrUnknownTenant) {
//
// data/product.go 的 PurgeInactive 只处理 ctx 里的租户的行。从 db := r.data.db.WithContext(ctx) 到
// total += res.RowsAffected 这一段换成
//
//	inactive := func(tx *gorm.DB) *gorm.DB {
//		return rows(tx).Where("status = ? AND updated_at < ?", biz.StatusInactive, before)
//	}
//	var total int64
//	for {
//		var recs []record
//		var deleted int64
//		err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//			if err := inactive(tx).Order("id").Limit(batch).Find(&recs).Error; err != nil || len(recs) == 0 {
//				return err
//			}
//			ids := make([]uint64, len(recs))
//			for i, rec := range recs {
//				ids[i] = rec.ID
//			}
//			// 带上条件再删：查出来之后又被重新启用的记录不删
//			res := inactive(tx).Delete(&record{}, ids)
//			deleted = res.RowsAffected
//			return res.Error
//		})
//		if err != nil {
//			return total, fmt.Errorf("product: purge inactive: %w", err)
//		}
//		total += deleted
//
// module.go 的 Jobs：任务执行时 ctx 里没有租户，本包也没有逐个租户执行的方法。在 Run 里查出分了业务库的租户，
// 一个个用 mtenant.WithID 放进 ctx 再调用 service。一家出错时接着执行后面的租户，最后把错误一起返回；
// import 加 "fmt"、"strconv" 和 "github.com/qq1060656096/drugox/mtenant"：
//
//	Run: func(ctx context.Context) error {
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
// 表要留在公共库、只按 tenant_id 分租户（TenantRows）时，也照上面改，有两处不同：Tenancy 写成 idb.TenantRows；
// 迁移留在 migrations/default/，只加 tenant_id 列和索引。样子是 account 模块（internal/module/account/data）。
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
