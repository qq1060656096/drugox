package data

import "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"

// Tenancy 是本模块的数据按租户分开的方式：表在当前租户所在的业务库里，同一个库里再按 tenant_id 列区分租户。
const Tenancy = idb.TenantShards
