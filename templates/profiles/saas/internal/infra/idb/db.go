package idb

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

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

// DB 按租户选择数据库，iscope 在服务调用时用它取得目标库和句柄。
type DB struct {
	dbs     *mdb.Manager
	tenancy Tenancy
}

// New 返回按 tenancy 从 dbs 选库的 DB。
func New(dbs *mdb.Manager, tenancy Tenancy) *DB {
	return &DB{dbs: dbs, tenancy: tenancy}
}

// Tenancy 返回创建 d 时的 Tenancy。
func (d *DB) Tenancy() Tenancy { return d.tenancy }

// Use 在 ctx 对应的库上调用 fn，fn 返回的错误原样返回：NoTenant、TenantRows 是公共库，
// TenantShards 是 ctx 里的租户所在的业务库：先查公共库的 tenant.db_name，查完再到 business 分组里按顺序找这个库：
//
//  1. 叫这个名字的连接：每个业务库一个连接，如每个业务库一个 SQLite 文件；
//  2. 登记了这个库的连接（db_names），用 mdb.Manager.Use 切过去：一个数据库实例放多个业务库
//     （PostgreSQL、Oracle 是 schema）。
//
// TenantShards 在认不出租户时返回包装 ErrUnknownTenant 的错误，配置里没有这个库时返回包装
// ErrDatabaseNotConfigured 的错误，都不调用 fn。TenantRows 不检查 ctx 里的租户，由模块用 TenantID 取出后按 tenant_id 过滤。
//
// 回调里只用 tx，不要把 tx 带出回调，不要在回调里再调用 Use，不要做慢操作；往下传 ctx 时用 tx.Statement.Context。
// 尤其不要在公共库的事务里用 TenantShards 的 Use：它要再借一个公共库的连接去查租户，
// SQLite 的公共库只有一个连接，会一直等到 ctx 超时。
func (d *DB) Use(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.UseTarget(ctx, func(_ mdb.Target, db *gorm.DB) error { return fn(db) })
}

// UseTarget 同 Use，另把实际选中的库的位置交给 fn，供 iscope 记录。
// 选库和借连接只做一次，库名和句柄一定对应。
func (d *DB) UseTarget(ctx context.Context, fn func(mdb.Target, *gorm.DB) error) error {
	if d.tenancy != TenantShards {
		db, err := d.dbs.Default()
		if err != nil {
			return fmt.Errorf("idb: %w", err)
		}
		return fn(mdb.Target{Group: Group, Conn: "default"}, db.WithContext(ctx))
	}
	id, err := TenantID(ctx)
	if err != nil {
		return err
	}
	name, err := databaseOf(ctx, d.dbs, id)
	if err != nil {
		return err
	}
	target, err := locate(d.dbs, name)
	if err != nil {
		return err
	}
	if target.Database != "" {
		return d.dbs.Use(ctx, target.Group, target.Database, func(db *gorm.DB) error { return fn(target, db) })
	}
	db, err := d.dbs.Conn(target.Group, target.Conn)
	if err != nil {
		return fmt.Errorf("idb: %w", err)
	}
	return fn(target, db.WithContext(ctx))
}

// Transaction 在 ctx 对应的库上开一个事务执行 fn：fn 返回错误或 panic 时回滚，否则提交。
// 事务只管这一个库，公共库和业务库的修改不能放在同一个事务里。回调里的规矩同 Use。
func (d *DB) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.Use(ctx, func(tx *gorm.DB) error { return tx.Transaction(fn) })
}
