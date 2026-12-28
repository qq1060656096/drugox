package idb

import "fmt"

// Tenancy 是模块的数据按租户分开的方式，见包文档。经过本包读写的模块在 data 包里用常量 Tenancy 声明。
type Tenancy int

const (
	// NoTenant 不分租户：数据在公共库里。go tool drugox module new 生成的模块也不分租户，
	// 但它们不经过本包（直接用 a.DB.MustDefault()），不声明 Tenancy。
	NoTenant Tenancy = iota
	// TenantRows 的数据在公共库里，模块自己按表里的 tenant_id 列区分租户。
	TenantRows
	// TenantShards 的数据在当前租户所在的业务库里。一个业务库里有好几家租户，模块还要自己按 tenant_id 列区分。
	TenantShards
)

// String 返回 t 的名字，如 TenantRows。
func (t Tenancy) String() string {
	switch t {
	case NoTenant:
		return "NoTenant"
	case TenantRows:
		return "TenantRows"
	case TenantShards:
		return "TenantShards"
	}
	return fmt.Sprintf("Tenancy(%d)", int(t))
}

// Group 返回 t 的表所在的分组：TenantShards 是 BusinessGroup，其他是 Group。模块的迁移放在 migrations/<分组>/。
func (t Tenancy) Group() string {
	if t == TenantShards {
		return BusinessGroup
	}
	return Group
}
