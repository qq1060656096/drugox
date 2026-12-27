package data

import (
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：表都在公共库里，开通记录 tenant_app 用 tenant_id 列区分租户。
// 应用和依赖（app、app_dependency）是平台的数据，不分租户。
const Tenancy = idb.TenantRows

// rows 返回在 db 上读写表 tenant_app 里 ctx 的租户的行的查询，除了新建，开通记录的读写都从它开始。
// 认不出租户时查询返回包着 idb.ErrUnknownTenant 的错误，不会碰到别家的行。
func rows(db *gorm.DB) *gorm.DB {
	q := db.Model(&subscriptionRecord{})
	id, err := idb.TenantID(db.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}
