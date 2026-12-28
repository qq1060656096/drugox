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

// DB 为直接使用 GORM 回调的调用方按 Tenancy 选库。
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

// Use 在选好的库上调用 fn，回调结束后归还本次借用的连接。下层调用使用 db.Statement.Context。
func (d *DB) Use(ctx context.Context, fn func(db *gorm.DB) error) error {
	role := Public
	if d.tenancy == TenantShards {
		role = Business
	}
	return role.Use(WithManager(ctx, d.dbs), func(ctx context.Context) error {
		db, err := role.DB(ctx)
		if err != nil {
			return err
		}
		return fn(db)
	})
}

// Transaction 在 ctx 对应的库上开一个事务执行 fn：fn 返回错误或 panic 时回滚，否则提交。
// 事务只管这一个库，公共库和业务库的修改不能放在同一个事务里。回调里的规矩同 Use。
func (d *DB) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return d.Use(ctx, func(tx *gorm.DB) error { return tx.Transaction(fn) })
}
