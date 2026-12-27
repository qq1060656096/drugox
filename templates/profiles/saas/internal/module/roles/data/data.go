package data

import (
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// Tenancy 是本模块的数据按租户分开的方式：表都在公共库里，用 tenant_id 列区分租户。
const Tenancy = idb.TenantRows

// rows 返回在 db 上读写表 tenant_role 里 ctx 的租户的内部角色的查询，用于按 ID 查询、列表、修改和删除角色。
// 认不出租户时查询返回包着 idb.ErrUnknownTenant 的错误，不会碰到别家的行。
func rows(db *gorm.DB) *gorm.DB {
	q := db.Model(&record{})
	id, err := idb.TenantID(db.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ? AND audience = ?", id, biz.AudienceInternal)
}

// assignments 返回在 db 上读表 tenant_account_role 里 ctx 的租户的行的查询，认不出租户时同 rows。
func assignments(db *gorm.DB) *gorm.DB {
	q := db.Model(&accountRoleRecord{})
	id, err := idb.TenantID(db.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}
