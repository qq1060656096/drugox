package idb

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// Public 是应用默认库。
const Public = mdb.Default

// Business 是当前租户所在的业务库。
const Business business = "business"

type business mdb.Database
type tenantKey struct{}

// ErrTenantChanged 表示绑定业务库后租户身份发生了变化。
var ErrTenantChanged = errors.New("idb: tenant changed")

// WithDB 在确定租户后绑定业务库，同时记录租户身份。
func (d business) WithDB(ctx context.Context, db *gorm.DB) context.Context {
	id, _ := TenantID(ctx)
	return mdb.Database(d).WithDB(context.WithValue(ctx, tenantKey{}, id), db)
}

func checkTenant(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	bound, ok := ctx.Value(tenantKey{}).(uint64)
	if !ok {
		return mdb.ErrDatabaseNotFound
	}
	id, err := TenantID(ctx)
	if err != nil {
		return err
	}
	if id != bound {
		return ErrTenantChanged
	}
	return nil
}

// DB 校验租户后取当前句柄。
func (d business) DB(ctx context.Context) (*gorm.DB, error) {
	if err := checkTenant(ctx); err != nil {
		return nil, err
	}
	return mdb.Database(d).DB(ctx)
}

// Transaction 校验租户后在业务库执行事务。
func (d business) Transaction(ctx context.Context, fn func(context.Context) error) error {
	if err := checkTenant(ctx); err != nil {
		return err
	}
	return mdb.Database(d).Transaction(ctx, fn)
}
