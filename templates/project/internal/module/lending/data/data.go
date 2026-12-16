// Package data 是借阅的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库和缓存），
// lending.go 的 lendingRepo 实现 biz.LendingRepo，通过 internal/infra/bizdb 读写表 readers、loans、lending_policies，
// 借出、还回一册用 book 模块的 stock 包，在同一个事务里完成；提交后删除图书的详情缓存。
package data

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
)

//drugox:if tenant_dbs

// // Tenancy 是本模块的数据按租户分开的方式：多库多租户，每个馆（租户）一个库，按 ctx 里的租户切库。
// const Tenancy = bizdb.TenantDBs

//drugox:else

// Tenancy 是本模块的数据按租户分开的方式：不分租户，表在共享业务库里。图书示例 saas（drugox new --example saas）
// 生成的是多库多租户：每个馆（租户）一个库，按 ctx 里的租户切库。图书示例的模块要用同一种方式。
const Tenancy = bizdb.NoTenant

//drugox:end

// DB 是业务库，模块里是 bizdb.New(a.DB, Tenancy)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// Data 是本模块仓储共用的数据源：业务库和图书详情所在的缓存 bin。模块里用 NewData 创建，交给 NewLendingRepo。
type Data struct {
	db    DB
	cache mcache.Cache
}

// NewData 返回在业务库 db 上读写、删除缓存 cache 里图书详情的 Data。模块里 db 是 bizdb.New(a.DB, Tenancy)，
// cache 是 a.Cache.Bin(Tenancy.CacheBin())。
func NewData(db DB, cache mcache.Cache) *Data {
	return &Data{db: db, cache: cache}
}

// now 返回截断到毫秒的当前时间（UTC）。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
