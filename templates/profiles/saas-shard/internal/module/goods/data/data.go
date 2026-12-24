package data

import (
	"context"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：表在当前租户所在的业务库里，同一个库里再按 tenant_id 列区分租户。
const Tenancy = idb.TenantShards

// DB 是业务库，模块里是 idb.New(a.DB, Tenancy)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// Data 是本模块仓储共用的数据源：业务库。模块里用 NewData 创建，交给 NewGoodsRepo。
type Data struct {
	db DB
}

// NewData 返回在业务库 db 上读写的 Data。模块里 db 是 idb.New(a.DB, Tenancy)。
func NewData(db DB) *Data {
	return &Data{db: db}
}
