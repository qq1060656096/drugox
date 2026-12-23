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
	// 但它们不经过本包（直接用 a.DB.MustDefault()），不声明 Tenancy。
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

// CacheBin 返回 t 的模块缓存详情用的 bin，即配置里 cache.bins 的名字：NoTenant 是 default，
// 分租户时是按租户隔离的 tenant（key 里自动带上 ctx 里的租户 ID，没有租户时读写报错）。
func (t Tenancy) CacheBin() string {
	if t == NoTenant {
		return "default"
	}
	return "tenant"
}

// sharedConn 是共享业务库在 default 分组里的连接名。
const sharedConn = "default"

// DB 是经过本包读写的模块的业务库，模块在 Boot 里用 New(a.DB, data.Tenancy) 创建。
type DB struct {
	dbs     *mdb.Manager
	tenancy Tenancy
}

// New 返回从 dbs 取业务库的 DB，模块里 dbs 是 a.DB，t 是模块的 Tenancy。
func New(dbs *mdb.Manager, t Tenancy) *DB {
	return &DB{dbs: dbs, tenancy: t}
}

// Tenancy 返回创建 d 时的 Tenancy。
func (d *DB) Tenancy() Tenancy { return d.tenancy }

// Use 在 ctx 对应的业务库上调用 fn，fn 返回的错误原样返回：NoTenant、TenantRows 是共享业务库，
// TenantDBs 是 ctx 里的租户的库，租户 <id> 的库叫 tenant_<id>，在 tenant 分组里按顺序找：
//
//  1. 叫 tenant_<id> 的连接：每个租户一个连接，如每个租户一个 SQLite 文件；
//  2. 登记了库 tenant_<id> 的连接（db_names），用 mdb.Manager.Use 切过去：一个数据库实例放多个租户库
//     （PostgreSQL、Oracle 是 schema）。
//
// TenantDBs 在 ctx 里没有租户、租户 ID 不合 TenantID 的规则、两处都找不到时返回包装 ErrUnknownTenant 的错误，不调用 fn。
// TenantRows 不检查 ctx 里的租户，由模块用 TenantID 取出后按 tenant_id 过滤。
// 回调里只用 tx，不要把 tx 带出回调，不要在回调里再调用 Use，不要做慢操作；往下传 ctx 时用 tx.Statement.Context。
func (d *DB) Use(ctx context.Context, fn func(tx *gorm.DB) error) error {
	if d.tenancy != TenantDBs {
		db, err := d.dbs.Conn(Group, sharedConn)
		if err != nil {
			return fmt.Errorf("idb: %w", err)
		}
		return fn(db.WithContext(ctx))
	}
	id, err := TenantID(ctx)
	if err != nil {
		return err
	}
	name := prefix + id
	if db, err := d.dbs.Conn(TenantGroup, name); err == nil {
		return fn(db.WithContext(ctx))
	} else if errors.Is(err, mdb.ErrGroupNotFound) {
		return fmt.Errorf("idb: %w", err)
	}
	err = d.dbs.Use(ctx, TenantGroup, name, fn)
	if errors.Is(err, mdb.ErrDatabaseNotFound) {
		return fmt.Errorf("%w %q: %w", ErrUnknownTenant, id, err)
	}
	return err
}

// Each 对每个业务库调用一次 fn：TenantDBs 对每个租户（Tenants）调用一次，传入的 ctx 带着这个租户的 ID，
// 一个租户失败不影响其他租户，所有错误合并返回，每条带着租户 ID；NoTenant、TenantRows 只有共享业务库，
// 只调用一次，ctx 原样传入（TenantRows 在 fn 里处理的是所有租户的行）。
func (d *DB) Each(ctx context.Context, fn func(ctx context.Context) error) error {
	if d.tenancy != TenantDBs {
		return fn(ctx)
	}
	ids, err := Tenants(d.dbs)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := fn(mtenant.WithID(ctx, id)); err != nil {
			errs = append(errs, fmt.Errorf("tenant %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}
