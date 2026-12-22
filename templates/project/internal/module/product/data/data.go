//drugox:file crud

package data

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
)

//drugox:if tenant_rows

// Tenancy 是本模块的数据按租户分开的方式：单库多租户。表在共享业务库里，有 tenant_id 列，
// 每次读写都按 ctx 里的租户过滤（见 rows），新建时填上 ctx 里的租户；ctx 里没有租户时返回 bizdb.ErrUnknownTenant。
// HTTP 请求用请求头 x-tenant-id、命令行用 --tenant-id 指定租户。
const Tenancy = bizdb.TenantRows

//drugox:elif tenant_dbs

// // Tenancy 是本模块的数据按租户分开的方式：多库多租户。每个租户一个库，按 ctx 里的租户切库；
// // ctx 里没有租户、或者这个租户没有库时返回 bizdb.ErrUnknownTenant。
// // HTTP 请求用请求头 x-tenant-id、命令行用 --tenant-id 指定租户。
// const Tenancy = bizdb.TenantDBs

//drugox:else

// // Tenancy 是本模块的数据按租户分开的方式：不分租户，表在共享业务库里，所有请求看到同一份。
// const Tenancy = bizdb.NoTenant

//drugox:end

// DB 是业务库，模块里是 bizdb.New(a.DB, Tenancy)：在 ctx 对应的业务库上调用 fn，Each 对每个业务库调用一次 fn。
// 分租户时 ctx 里没有租户等情况返回包装 bizdb.ErrUnknownTenant 的错误。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Each(ctx context.Context, fn func(ctx context.Context) error) error
}

// Data 是本模块各个仓储共用的数据源：业务库和缓存。模块的 Boot 里用 NewData 创建一个，交给各个 NewXxxRepo。
type Data struct {
	db    DB
	cache mcache.Cache
}

// NewData 返回在业务库 db 上读写、用 cache 缓存的 Data。模块里 db 是 bizdb.New(a.DB, Tenancy)，
// cache 是 a.Cache.Bin(Tenancy.CacheBin())。
func NewData(db DB, cache mcache.Cache) *Data {
	return &Data{db: db, cache: cache}
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致：写入后留在结构体里的时间和之后从库里读出来的相同。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
