package data

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：多库多租户，每个馆（租户）一个库，按 ctx 里的租户切库。
const Tenancy = idb.TenantDBs

// DB 是业务库，模块里是 idb.New(a.DB, Tenancy)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// Data 是本模块仓储共用的数据源：业务库。模块里用 NewData 创建，交给 NewLendingRepo。
type Data struct {
	db DB
}

// NewData 返回在业务库 db 上读写的 Data。模块里 db 是 idb.New(a.DB, Tenancy)，和 book 模块用的是同一个库。
func NewData(db DB) *Data {
	return &Data{db: db}
}

// now 返回截断到毫秒的当前时间（UTC）。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
