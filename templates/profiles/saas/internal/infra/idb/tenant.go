package idb

import (
	"context"
	"database/sql"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"
)

// TenantID 返回 ctx 里的租户 ID，即 tenant.tenant_id：TenantRows、TenantShards 的模块读写前调用，按 tenant_id 过滤。
// 只认大于 0 的整数，而且只认规范的写法（007 不算 7），见 mtenant.IDInt64。
//
// ctx 里没有租户时返回同时包装 ErrUnknownTenant 和 mtenant.ErrNotFound 的错误；
// 不是正整数时返回同时包装 ErrUnknownTenant 和 mtenant.ErrInvalidID 的错误。不检查这个租户存不存在。
func TenantID(ctx context.Context) (uint64, error) {
	id, err := mtenant.IDInt64(ctx)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnknownTenant, err)
	}
	return uint64(id), nil
}

// businessName 优先用已借到的公共库查租户，避免在单连接的池里再次借连接。
func businessName(ctx context.Context, dbs *mdb.Manager) (string, error) {
	id, err := TenantID(ctx)
	if err != nil {
		return "", err
	}
	b, err := Public.lookup(ctx)
	if err != nil {
		return "", err
	}
	if b != nil && b.inTransaction() {
		return "", fmt.Errorf("%w: use business before starting a public transaction", ErrInvalidScope)
	}
	var public *gorm.DB
	if b != nil {
		public, err = b.database(ctx)
	} else {
		public, err = dbs.Default()
	}
	if err != nil {
		return "", fmt.Errorf("idb: %w", err)
	}
	var name sql.NullString // 没分业务库时是 NULL
	res := public.WithContext(ctx).Raw("SELECT db_name FROM tenant WHERE tenant_id = ?", id).Scan(&name)
	switch {
	case res.Error != nil:
		return "", fmt.Errorf("idb: find the database of tenant %d: %w", id, res.Error)
	case res.RowsAffected == 0:
		return "", fmt.Errorf("%w: tenant %d does not exist", ErrUnknownTenant, id)
	case name.String == "":
		return "", fmt.Errorf("%w: tenant %d has no business database", ErrUnknownTenant, id)
	}
	return name.String, nil
}
