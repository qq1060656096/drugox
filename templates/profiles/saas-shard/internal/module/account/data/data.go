package data

import (
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：表 tenant_account 在公共库里，用 tenant_id 列区分租户。
// 不放在业务库里：注册时账号要和租户在同一个事务里建，登录和鉴权也不用先切库。
const Tenancy = idb.TenantRows

// Data 是本模块仓储共用的数据源：公共库。模块里用 NewData 创建，交给 NewAccountRepo。
type Data struct {
	db *idb.DB
}

// NewData 返回在公共库 db 上读写的 Data。模块里 db 是 idb.New(a.DB, Tenancy)。
func NewData(db *idb.DB) *Data {
	return &Data{db: db}
}

// rows 返回在 tx 上读写表 tenant_account 里 ctx 的租户的行的查询，本包的读写都从它开始。
// 认不出租户时查询返回包着 idb.ErrUnknownTenant 的错误，不会碰到别家的行。
// 它不管删没删，查没删的还要自己加上 is_del = 0。
func rows(tx *gorm.DB) *gorm.DB {
	q := tx.Model(&record{})
	id, err := idb.TenantID(tx.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}
