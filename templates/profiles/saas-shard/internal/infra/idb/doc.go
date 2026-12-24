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
