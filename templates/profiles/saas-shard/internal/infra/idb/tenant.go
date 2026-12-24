package idb

import (
	"context"
	"database/sql"
	"fmt"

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

// databaseOf 查公共库，返回租户 id 的业务库名 tenant.db_name；没有这个租户、还没给它分业务库时返回包装 ErrUnknownTenant 的错误。
// 返回时查询已经结束、连接已经还回去：公共库可能只有一个连接（SQLite），占着它再做别的会互相等待。
func databaseOf(ctx context.Context, dbs *mdb.Manager, id uint64) (string, error) {
	db, err := dbs.Default()
	if err != nil {
		return "", fmt.Errorf("idb: %w", err)
	}
	var name sql.NullString // 没分业务库时是 NULL
	res := db.WithContext(ctx).Raw("SELECT db_name FROM tenant WHERE tenant_id = ?", id).Scan(&name)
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
