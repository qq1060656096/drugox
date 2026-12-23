// Package idb 是分租户的模块访问业务库的入口：按 ctx 里的租户选库，模块的业务数据都通过它读写，不直接取 a.DB 的连接。
// 本项目的图书模块（internal/module 下的 book、lending、notice）都经过它，每个租户一个库。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头，
// 和 drugox 以 m 开头的组件包（mdb、mtenant 等）、不带前缀的业务模块区分开。
//
// 经过本包的模块在自己的 data 包里用常量 Tenancy 声明数据怎么按租户分开：
//
//	NoTenant    不分租户：数据在共享业务库里，所有请求看到同一份。
//	TenantRows  单库多租户：数据在共享业务库里，表有 tenant_id 列，
//	            模块读写时用 TenantID 取 ctx 里的租户、按 tenant_id 过滤。
//	TenantDBs   多库多租户：每个租户一个库 tenant_<租户 ID>，
//	            按 ctx 里的租户找到这个库，表里不用 tenant_id 列。
//
// go tool drugox module new 生成的模块不经过本包：表在共享业务库里，直接用 a.DB.MustDefault() 读写，不分租户。
// 要分租户时手工改成经过本包，见下面的“把模块改成分租户”。
//
// 共享业务库是数据库配置 default 分组（Group）的 default 连接，即 database.default.default，也就是应用的默认库
// a.DB.MustDefault()，迁移在项目的 migrations/default/；租户库在 tenant 分组（TenantGroup），即 database.tenant，
// 迁移在 migrations/tenant/，对每个租户库各执行一遍。同一个项目里分租户和不分租户的模块可以同时存在。
//
// ctx 里的租户：HTTP 请求由租户中间件（config.yaml 的 tenant 段）放进去，消息处理时由 mqueue 放回，
// 命令行由 CommandContext 放进去。中间件不强制带租户：不分租户的模块不需要；分租户的模块在 ctx 里没有租户、
// 租户 ID 不合规（TenantID 是项目对租户 ID 的规则）、或者（TenantDBs）这个租户没有库时返回 ErrUnknownTenant，
// 不会落到别的租户的数据。缓存也按 Tenancy 选 bin（CacheBin）：分租户的模块用按租户隔离的 bin，key 里自动带上租户 ID。
//
// 租户中间件识别出的租户是客户端填的，只能用来选租户，不是访问授权：有鉴权的项目在鉴权中间件里确认当前用户属于这个租户，
// 不一致时返回 403，再用 mtenant.WithID 换成用户所属的租户。
//
// 要逐个处理所有租户的后台任务（如转发发件箱、清理过期数据）用 DB.Each。
//
// # 把模块改成分租户
//
// go tool drugox module new 生成的模块不分租户：表在共享业务库（database.default）里，Boot 把 a.DB.MustDefault()
// 交给 data.NewData，仓储从 r.data.db.WithContext(ctx) 开始读写，缓存用 cache.bins.default。要分租户就改成经过本包读写，
// 写法照本项目的 book 模块（internal/module/book）。最好在模块刚生成、迁移还没执行时改。
// 只消费消息的模块（--consume）没有表，不用改。
//
// 下面以 go tool drugox module new product 生成的模块为例，文件都在 internal/module/product/ 下；别的模块把
// product、Product、products 换成自己的名字。<项目> 是 go.mod 里的模块路径，“import 加 idb”加的是
// "<项目>/internal/infra/idb"。带 --with-queue、--with-job 生成的模块多出来的几处单独标明，没有的跳过。
// 代码里的注释（如 data/doc.go、module.go 的包文档说的默认库、cache.bins.default）跟着改，下面不一一列出。
//
// 改成 TenantDBs（每个租户一个库），共 6 步。
//
// 第 1 步，data/data.go：import 加 "context" 和 idb；在 type Data struct 前面加上常量 Tenancy 和接口 DB：
//
//	// Tenancy 是本模块的数据按租户分开的方式：多库多租户，每个租户一个库，按 ctx 里的租户切库。
//	const Tenancy = idb.TenantDBs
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
//		db    DB
//		cache mcache.Cache
//	}
//
//	func NewData(db DB, cache mcache.Cache) *Data {
//
// 第 2 步，data/product.go：import 加 idb。r.data.db 不再是 *gorm.DB，没有 WithContext：每个方法的读写放进
// r.data.db.Use(ctx, func(tx *gorm.DB) error { ... }) 的回调，回调里只用 tx，回调外面要用的结果先在外面声明，
// 读写缓存（r.forget）留在回调外面；几条语句要在一个事务里时用 r.data.db.Transaction，参数和 Use 一样。
// 包里收 *gorm.DB 的函数 find 不用改，传给它回调里的 tx。逐个方法改。
//
// Save，把
//
//	if err := r.data.db.WithContext(ctx).Create(&rec).Error; err != nil {
//
// 换成
//
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error { return tx.Create(&rec).Error })
//	if err != nil {
//
// Update，从 db := r.data.db.WithContext(ctx) 到 rec, err := find(db, p.ID) 这一段（后面的 if err != nil 不动）换成
//
//	var rec record
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		// 用 map 只更新这几列；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
//		err := tx.Model(&record{}).Where("id = ?", p.ID).Updates(map[string]any{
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
// FindByID，分租户的模块的缓存按租户隔离，认不出租户时读缓存这一步就失败，用 CacheError 把它换成 ErrUnknownTenant。把
//
//		return find(r.data.db.WithContext(ctx), id)
//	})
//	if err != nil {
//		return nil, err
//
// 换成
//
//		var rec record
//		err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//			var err error
//			rec, err = find(tx, id)
//			return err
//		})
//		return rec, err
//	})
//	if err != nil {
//		return nil, idb.CacheError(err)
//
// List，从 db := r.data.db.WithContext(ctx) 到 items := make([]*biz.Product, len(recs)) 的前一行这一段换成
//
//	var total int64
//	var recs []record
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		if err := tx.Model(&record{}).Count(&total).Error; err != nil {
//			return fmt.Errorf("product: count: %w", err)
//		}
//		if err := tx.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
//			return fmt.Errorf("product: list: %w", err)
//		}
//		return nil
//	})
//	if err != nil {
//		return nil, 0, err
//	}
//
// Delete，从 res := r.data.db.WithContext(ctx).Delete(&record{}, id) 到 return r.forget(ctx, id) 的前一行这一段换成
//
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		res := tx.Delete(&record{}, id)
//		if res.Error != nil {
//			return fmt.Errorf("product: delete %d: %w", id, res.Error)
//		}
//		if res.RowsAffected == 0 {
//			return biz.ErrNotFound
//		}
//		return nil
//	})
//	if err != nil {
//		return err
//	}
//
// PurgeInactive（带 --with-job 的模块才有），它只处理 ctx 里的租户的库，逐个租户执行写在第 3 步的 module.go 里。
// 从 db := r.data.db.WithContext(ctx) 到 total += res.RowsAffected 这一段换成
//
//	inactive := func(tx *gorm.DB) *gorm.DB {
//		return tx.Model(&record{}).Where("status = ? AND updated_at < ?", biz.StatusInactive, before)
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
// 第 3 步，module.go：import 加 idb。库和缓存的 bin 都随 data.Tenancy，Boot 里把
//
//	cache, err := a.Cache.Bin("default")
//
// 换成
//
//	cache, err := a.Cache.Bin(data.Tenancy.CacheBin())
//
// 把
//
//	d := data.NewData(a.DB.MustDefault(), cache)
//
// 换成
//
//	d := data.NewData(idb.New(a.DB, data.Tenancy), cache)
//
// Commands 里给命令加上选择租户的参数 --tenant-id，把
//
//	return []*cobra.Command{entry.Command(lctx, func() *service.ProductService { return svc })}
//
// 换成
//
//	cmd := entry.Command(lctx, func() *service.ProductService { return svc })
//	idb.Flags(lctx, cmd, data.Tenancy) // 加 --tenant-id
//	return []*cobra.Command{cmd}
//
// Jobs（带 --with-job 的模块才有），任务执行时 ctx 里没有租户，用 Each 逐个租户执行：Run 的函数体整个放进 Each 的回调，
// Run 变成
//
//	Run: func(ctx context.Context) error {
//		return idb.New(a.DB, data.Tenancy).Each(ctx, func(ctx context.Context) error {
//			reply, err := svc.PurgeInactiveProducts(ctx, &service.PurgeInactiveProductsRequest{})
//			if err != nil {
//				return err
//			}
//			a.Log.Channel("product").InfoContext(ctx, "inactive records purged", "count", reply.Deleted)
//			return nil
//		})
//	},
//
// 第 4 步，entry：认不出租户时 service 返回 ErrUnknownTenant，各入口把它转成自己的错误。
//
// entry/cmd.go：import 加 idb。命令从 --tenant-id 取租户放进 ctx，create、get、list 三处的
//
//	ctx := cmd.Context()
//
// 都换成
//
//	ctx, err := idb.CommandContext(cmd)
//	if err != nil {
//		return err
//	}
//
// cmdError 的 switch 里，在 case errors.Is(err, biz.ErrNotFound) 这个分支后面加一个分支：
//
//	case errors.Is(err, idb.ErrUnknownTenant):
//		return errors.New(idb.TenantMessage(ctx, err))
//
// entry/http.go（发布的程序没有 serve 时没有这个文件）：import 加 idb。httpError 最后的 return err 前面加上
//
//	if errors.Is(err, idb.ErrUnknownTenant) {
//		return mhttpx.BadRequest(idb.TenantMessage(ctx, err))
//	}
//
// entry/consumer.go（带 --with-queue 的模块才有）：import 加 idb。认不出租户的消息再试也不会成功，直接进死信，
// consumeError 里把
//
//	if errors.Is(err, biz.ErrNotFound) {
//
// 换成
//
//	if errors.Is(err, biz.ErrNotFound) || errors.Is(err, idb.ErrUnknownTenant) {
//
// 第 5 步，迁移：模块的迁移文件从 migrations/default/ 移到 migrations/tenant/，序号改成接在 tenant 分组已有迁移的后面，
// 文件名的其余部分不变，如 000001_<日期>_create_products.product.sqlite.sql 改成 000004_<日期>_create_products.product.sqlite.sql。
// 每个分组的序号要连续：模块刚生成、它的迁移是 migrations/default/ 里最后一个时移最省事；
// 后面还有别的迁移时，那些迁移的序号跟着往前改。移走后 migrations/default/ 空了就删掉这个目录，
// 空的分组目录编译不过。
// 已经在共享业务库执行过的迁移不要移、不要改序号：在 migrations/tenant/ 另写建表的迁移，数据自己搬。
//
// 第 6 步，测试 data/product_test.go：import 的 "<项目>/internal/infra/idbtest" 换成 "<项目>/internal/infra/idb/idbtest"
// （两个包同名，后一个按 Tenancy 建库、给出带租户的 ctx），然后每一处都换：
//
//	idbtest.Open(t)     换成 idbtest.Open(t, Tenancy)
//	idbtest.Cache(t)    换成 idbtest.Cache(t, Tenancy)
//	ctx := t.Context()  换成 ctx := idbtest.Context(t, Tenancy)
//
// TestRepoPurgeInactive（带 --with-job 的模块才有）里直接改库的那一句也放进 Use：import 加 "gorm.io/gorm"，把
//
//	require.NoError(t, db.WithContext(ctx).Model(&record{}).Where("id IN ?", ids[:4]).Update("updated_at", old).Error)
//
// 换成
//
//	require.NoError(t, db.Use(ctx, func(tx *gorm.DB) error {
//		return tx.Model(&record{}).Where("id IN ?", ids[:4]).Update("updated_at", old).Error
//	}))
//
// entry、service、biz 的测试用内存里的仓储，不用改。两个租户互相读不到对方的记录、没带租户时返回 ErrUnknownTenant
// 的测试，照 internal/module/book/data/book_test.go 的 TestTenantsKeepTheirBooks 补一个。
//
// 改完执行 make check，再执行 make init 给每个租户库建表。之后命令行用 --tenant-id <租户 ID> 指定租户，
// HTTP 请求用请求头 x-tenant-id；新建事件（--with-queue）带着发送时的租户，消费者处理时 ctx 里是同一个租户。
//
// 改成 TenantRows（表留在共享业务库里，用 tenant_id 列区分租户）：先做上面的第 1、2、3、4、6 步，
// 其中第 1 步的常量写成 const Tenancy = idb.TenantRows；迁移留在 migrations/default/，不做第 5 步。
// 本包只选库，不替查询加条件，按租户过滤由模块自己写，再做下面 4 步。
//
// 第 1 步，迁移：给表加 tenant_id 列（不能为空）和索引 (tenant_id, id)，唯一索引也以 tenant_id 开头。
// 列的类型用项目的数据库放字符串的类型，能放下 56 个字符（租户 ID 的上限，见 TenantID）。
// 迁移还没执行过时直接改建表的迁移；执行过了就用 go tool drugox migrate new product add_tenant_id 新增一个。
// SQLite 的建表迁移改成这样：
//
//	CREATE TABLE products (
//	    id          INTEGER PRIMARY KEY AUTOINCREMENT,  -- 记录 ID
//	    tenant_id   TEXT     NOT NULL,                   -- 租户 ID
//	    name        TEXT     NOT NULL,                   -- 名称，最长 100 个字符（由 service 校验）
//	    ...
//	);
//
//	CREATE INDEX idx_products_status ON products (status);
//	CREATE INDEX idx_products_tenant ON products (tenant_id, id);
//
// 第 2 步，data/product.go 的 record 加字段 TenantID，标签 json:"-" 让它不进缓存：
//
//	TenantID string `json:"-"`
//
// 再加上函数 rows，模块对这张表的每条读写都从它开始；ctx 里没有租户时查询返回 ErrUnknownTenant，不会碰到别的租户的行：
//
//	// rows 返回在 tx 上读写表 products 里 ctx 的租户的行的查询，本模块的读写都从它开始。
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
// 第 3 步，data/product.go 的读写改成从 rows 开始。下面左边是做完上面“改成 TenantDBs”第 2 步之后的写法：
//
//	Update  tx.Model(&record{}).Where("id = ?", p.ID)  换成 rows(tx).Where("id = ?", p.ID)
//	List    tx.Model(&record{}).Count(&total)          换成 rows(tx).Count(&total)
//	List    tx.Order("id DESC")                        换成 rows(tx).Order("id DESC")
//	Delete  tx.Delete(&record{}, id)                   换成 rows(tx).Delete(&record{}, id)
//	find    db.First(&rec, id)                         换成 rows(db).First(&rec, id)
//
// Save 新建时填上租户，把
//
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error { return tx.Create(&rec).Error })
//
// 换成
//
//	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
//		id, err := idb.TenantID(ctx)
//		if err != nil {
//			return err
//		}
//		rec.TenantID = id
//		return tx.Create(&rec).Error
//	})
//
// PurgeInactive（带 --with-job 的模块才有）处理所有租户的行，inactive 不从 rows 开始；任务的 ctx 里没有租户
// （Each 对 TenantRows 只调用一次，ctx 原样传入），删缓存时带上记录的租户：import 加
// "github.com/qq1060656096/drugox/mtenant"，把
//
//	if err := r.forget(ctx, rec.ID); err != nil {
//
// 换成
//
//	if err := r.forget(mtenant.WithID(ctx, rec.TenantID), rec.ID); err != nil {
//
// 以后加的查询、Join、原生 SQL 也从 rows 开始，或者自己带上 tenant_id 的条件。
//
// 第 4 步，测试：在 data/product_test.go 里加一个测试，用 idbtest.WithTenant 换租户，
// 检查一个租户读不到、改不了、删不了另一个租户的行。
package idb

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// 数据库配置里的分组，也是项目 migrations/ 下的目录名。
const (
	// Group 是共享业务库所在的分组，即配置里的 database.default，库是它的 default 连接。
	Group = "default"
	// TenantGroup 是租户库所在的分组，即配置里的 database.tenant，每个租户一个库 tenant_<租户 ID>。
	TenantGroup = "tenant"
)

// ErrUnknownTenant 表示分租户的模块用不了 ctx 里的租户：没有租户（同时包装 mtenant.ErrNotFound）、
// 租户 ID 不合 TenantID 的规则（同时包装 mtenant.ErrInvalidID），或者（TenantDBs）这个租户没有库。
// 不分租户的模块不会返回它。HTTP 入口把它转成 400、命令行把它转成错误，提示语用 TenantMessage 取；
// 消息处理函数把它当作重试也不会成功的错误（mqueue.Permanent）。
var ErrUnknownTenant = errors.New("idb: unknown tenant")

// Transaction 在 ctx 对应的业务库上开一个事务执行 fn：fn 返回错误或 panic 时回滚，否则提交。
// 回调里的规矩同 Use。
func (d *DB) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.Use(ctx, func(tx *gorm.DB) error { return tx.Transaction(fn) })
}
