package idb

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"
)

// Tenancy 是模块的数据按租户分开的方式，见包文档。经过本包读写的模块在 data 包里用常量 Tenancy 声明。
type Tenancy int

const (
	// NoTenant 不分租户：数据在共享业务库里。go tool drugox module new 生成的模块也不分租户，
	// 但它们不经过本包（使用 mdb.Default），不声明 Tenancy。
	NoTenant Tenancy = iota
	// TenantRows 单库多租户：数据在共享业务库里，按表里的 tenant_id 列区分租户。
	TenantRows
	// TenantDBs 多库多租户：每个租户一个库。
	TenantDBs
)

// String 返回 t 的名字，如 TenantRows。
func (t Tenancy) String() string {
	switch t {
	case NoTenant:
		return "NoTenant"
	case TenantRows:
		return "TenantRows"
	case TenantDBs:
		return "TenantDBs"
	}
	return fmt.Sprintf("Tenancy(%d)", int(t))
}

// Group 返回 t 的表所在的分组：TenantDBs 是 TenantGroup，其他是 Group。模块的迁移放在 migrations/<分组>/。
func (t Tenancy) Group() string {
	if t == TenantDBs {
		return TenantGroup
	}
	return Group
}

// CacheBin 返回 t 的模块用缓存时用的 bin，即配置里 cache.bins 的名字：NoTenant 是 default，
// 分租户时是按租户隔离的 tenant（key 里自动带上 ctx 里的租户 ID，没有租户时读写报错）。
func (t Tenancy) CacheBin() string {
	if t == NoTenant {
		return "default"
	}
	return "tenant"
}

type tenantKey struct{}

const tenantDB mdb.Database = "tenant"

// Bind 在入口根据租户选择连接。只有明确使用共享库的模块才绑定默认库。
func (t Tenancy) Bind(ctx context.Context, dbs *mdb.Manager) (context.Context, error) {
	if t != TenantDBs {
		c, err := dbs.Default()
		if err != nil {
			return nil, err
		}
		return mdb.Default.WithDB(ctx, c.DB()), nil
	}
	id, err := TenantID(ctx)
	if err != nil {
		return nil, err
	}
	c, err := dbs.Conn(TenantGroup, prefix+id)
	if errors.Is(err, mdb.ErrConnNotFound) {
		return nil, fmt.Errorf("%w %q: %w", ErrUnknownTenant, id, err)
	}
	if err != nil {
		return nil, err
	}
	return tenantDB.WithDB(context.WithValue(ctx, tenantKey{}, id), c.DB()), nil
}

func (t Tenancy) role(ctx context.Context) (mdb.Database, error) {
	if t != TenantDBs {
		return mdb.Default, nil
	}
	id, err := TenantID(ctx)
	if err != nil {
		return "", err
	}
	bound, ok := ctx.Value(tenantKey{}).(string)
	if !ok {
		return "", mdb.ErrDatabaseNotFound
	}
	if id != bound {
		return "", fmt.Errorf("%w: tenant changed", ErrUnknownTenant)
	}
	return tenantDB, nil
}

// DB 校验租户后取得入口绑定的会话或当前事务。
func (t Tenancy) DB(ctx context.Context) (*gorm.DB, error) {
	d, err := t.role(ctx)
	if err != nil {
		return nil, err
	}
	return d.DB(ctx)
}

// Transaction 在当前库上开启事务，回调向下传递子上下文。
func (t Tenancy) Transaction(ctx context.Context, fn func(context.Context) error) error {
	d, err := t.role(ctx)
	if err != nil {
		return err
	}
	return d.Transaction(ctx, fn)
}

// Each 为定时任务逐库绑定上下文。单个租户失败不影响其他租户。
func (t Tenancy) Each(ctx context.Context, dbs *mdb.Manager, fn func(context.Context) error) error {
	run := func(ctx context.Context) error {
		child, err := t.Bind(ctx, dbs)
		if err != nil {
			return err
		}
		return fn(child)
	}
	if t != TenantDBs {
		return run(ctx)
	}
	ids, err := Tenants(dbs)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := run(mtenant.WithID(ctx, id)); err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}
