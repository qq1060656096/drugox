package data

import (
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
)

// Tenancy 是本模块的数据按租户分开的方式：多库多租户，每个馆（租户）一个库，按 ctx 里的租户切库。
const Tenancy = idb.TenantDBs

// now 返回截断到毫秒的当前时间（UTC）。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// utc 把可以为空的时间 t 换成 UTC。
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
