// Package idb 是模块访问业务库的入口：模块的业务数据都通过它读写，模块不直接取 a.DB 的连接。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头，
// 和 drugox 以 m 开头的组件包（mdb、mtenant 等）、不带前缀的业务模块区分开。
//
// 每个模块在自己的 data 包里用常量 Tenancy 声明数据怎么按租户分开：
//
//	NoTenant    不分租户：数据在共享业务库里，所有请求看到同一份。
//	TenantRows  单库多租户：数据在共享业务库里，表有 tenant_id 列，
//	            模块读写时用 TenantID 取 ctx 里的租户、按 tenant_id 过滤。
//	TenantDBs   多库多租户：每个租户一个库 tenant_<租户 ID>，
//	            按 ctx 里的租户找到这个库，表里不用 tenant_id 列。
//
// drugox module new 生成的模块都是 NoTenant，要分租户时手工改，见下面的“把模块改成分租户”。
//
// 共享业务库是数据库配置 business 分组（Group）的 default 连接，迁移在项目的 migrations/business/；
// 租户库在 tenant 分组（TenantGroup），迁移在 migrations/tenant/，对每个租户库各执行一遍。
// 同一个项目里三种模块可以同时存在。只有 drugox new --example saas 生成的项目配了 tenant 分组，
// 其他项目要用 TenantDBs 时，先照它在 config/config.yaml 里加上 database.tenant。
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
// 模块里跟着 Tenancy 变的部分不用改：命令行的 --tenant-id（Flags）、缓存的 bin（CacheBin），
// 以及 HTTP 接口、消息处理遇到 ErrUnknownTenant 时的处理。
//
// 改成 TenantDBs（每个租户一个库），drugox new --example saas 的 book、lending、notice 是完整的例子：
//
//   - data/data.go 的常量 Tenancy 改成 idb.TenantDBs。
//   - 模块的迁移文件放到 migrations/tenant/，序号接在这个分组已有迁移的后面。
//     每个分组的序号要连续：模块刚生成、它的迁移是 migrations/business/ 里最后一个时移最省事；
//     后面还有别的迁移时，那些迁移的序号跟着往前改。移走后 migrations/business/ 空了就删掉这个目录，
//     空的分组目录编译不过。
//     已经在共享业务库执行过的迁移不要移、不要改序号：在 migrations/tenant/ 另写建表的迁移，数据自己搬。
//   - 测试里用 idbtest.WithTenant 给 ctx 带上租户。
//
// 改成 TenantRows（表在共享业务库里，用 tenant_id 列区分）：
//
//   - data/data.go 的常量 Tenancy 改成 idb.TenantRows。
//   - 迁移里给表加 tenant_id 列（不能为空）和索引 (tenant_id, id)；唯一索引也以 tenant_id 开头。
//   - data 包的记录类型加字段 TenantID（标签 json:"-"，不放进缓存），新建时用 TenantID(ctx) 取租户填上。
//   - 模块的每条读写都从同一个函数 rows 开始，在这个函数里按租户过滤（写法见下），Join、原生 SQL 也一样。
//   - 处理所有租户的后台任务不按 tenant_id 过滤；删缓存时用 mtenant.WithID(ctx, rec.TenantID) 带上记录的租户。
//   - 测试里用 idbtest.WithTenant 给 ctx 带上租户，并检查一个租户读不到、改不了另一个租户的行。
//
// rows 的写法：ctx 里没有租户时查询返回 ErrUnknownTenant，不会碰到别的租户的行。
//
//	func rows(tx *gorm.DB) *gorm.DB {
//		q := tx.Model(&record{})
//		id, err := idb.TenantID(tx.Statement.Context)
//		if err != nil {
//			_ = q.AddError(err)
//			return q
//		}
//		return q.Where("tenant_id = ?", id)
//	}
package idb

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// 数据库配置里的分组，也是项目 migrations/ 下的目录名。
const (
	// Group 是共享业务库所在的分组，即配置里的 database.business，库是它的 default 连接。
	Group = "business"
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
