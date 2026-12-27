package iscope

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
)

// Database 是数据库角色。
type Database string

const (
	// Public 是公共库。
	Public Database = "public"
	// Business 是当前租户所在的业务库。
	Business Database = "business"
)

var (
	// ErrManagerNotFound 表示入口没有传入数据库管理器。
	ErrManagerNotFound = errors.New("iscope: no database manager")
	// ErrScopeNotFound 表示没有借用指定的库，或者回调已经结束。
	ErrScopeNotFound = errors.New("iscope: no active scope")
	// ErrInvalidScope 表示数据库角色、租户或嵌套方式不合法。
	ErrInvalidScope = errors.New("iscope: invalid scope")
)

type dbKey Database
type transactionKey struct{}
type activeKey struct{}

// binding 只在一次借用或事务的回调内有效。同名的内层绑定暂时遮住外层的句柄。
type binding struct {
	db       *gorm.DB
	tenantID uint64
	closed   atomic.Bool
}

func (d Database) bind(ctx context.Context, db *gorm.DB, tenantID uint64, fn func(context.Context) error) error {
	b := &binding{db: db, tenantID: tenantID}
	defer b.closed.Store(true)
	ctx = context.WithValue(ctx, dbKey(d), b)
	return fn(context.WithValue(ctx, activeKey{}, b))
}

// lookup 区分尚未借用和已经失效，后者不能重新借库。
func (d Database) lookup(ctx context.Context) (*binding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d != Public && d != Business {
		return nil, fmt.Errorf("%w: unknown database %q", ErrInvalidScope, d)
	}
	// 内层回调返回之后，不能再用它的 ctx 去取外层的库。
	if active, _ := ctx.Value(activeKey{}).(*binding); active != nil && active.closed.Load() {
		return nil, ErrScopeNotFound
	}
	b, _ := ctx.Value(dbKey(d)).(*binding)
	if b == nil {
		return nil, nil
	}
	if b.closed.Load() {
		return nil, ErrScopeNotFound
	}
	if d == Business {
		id, err := idb.TenantID(ctx)
		if err != nil {
			return nil, err
		}
		if id != b.tenantID {
			return nil, fmt.Errorf("%w: tenant changed", ErrInvalidScope)
		}
	}
	return b, nil
}

// DB 只取当前调用已借的库，保留调用方补充的租户、截止时间等信息。
func DB(ctx context.Context, d Database) (*gorm.DB, error) {
	b, err := d.lookup(ctx)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrScopeNotFound
	}
	return b.db.WithContext(ctx), nil
}

// Use 借用指定的库。已经借过时直接复用，包括事务里的句柄。
func (d Database) Use(ctx context.Context, fn func(context.Context) error) error {
	b, err := d.lookup(ctx)
	if err != nil {
		return err
	}
	if b != nil {
		return fn(ctx)
	}
	if _, ok := ctx.Value(managerKey{}).(memoryRepositories); ok {
		return fn(ctx)
	}
	dbs, _ := ctx.Value(managerKey{}).(*mdb.Manager)
	if dbs == nil {
		return ErrManagerNotFound
	}
	tenancy := idb.NoTenant
	var tenantID uint64
	if d == Business {
		// 公共库可能只有一条连接，事务中再借它查询租户会互相等待。
		if ctx.Value(transactionKey{}) == Public {
			return fmt.Errorf("%w: use business before starting a public transaction", ErrInvalidScope)
		}
		tenantID, err = idb.TenantID(ctx)
		if err != nil {
			return err
		}
		tenancy = idb.TenantShards
	}
	return idb.New(dbs, tenancy).Use(ctx, func(db *gorm.DB) error {
		// 保留 mdb.Use 的切库标记，整个下层调用都在借用回调内。
		return d.bind(db.Statement.Context, db, tenantID, fn)
	})
}

// TransactionDatabase 返回当前事务所在的库。即使同时借了两个库，也只有一个库参与事务。
func TransactionDatabase(ctx context.Context) (Database, error) {
	d, ok := ctx.Value(transactionKey{}).(Database)
	if !ok {
		return "", fmt.Errorf("%w: transaction required", ErrScopeNotFound)
	}
	b, err := d.lookup(ctx)
	if err != nil {
		return "", err
	}
	if b == nil {
		return "", ErrScopeNotFound
	}
	return d, nil
}

// Transaction 在指定的库上开启事务。返回错误或发生 panic 时回滚，不允许嵌套事务。
func (d Database) Transaction(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(transactionKey{}) != nil {
		return fmt.Errorf("%w: nested transaction", ErrInvalidScope)
	}
	return d.Use(ctx, func(ctx context.Context) error {
		b, err := d.lookup(ctx)
		if err != nil {
			return err
		}
		if b == nil {
			// 内存仓储测试没有真实的数据库事务。
			return fn(context.WithValue(ctx, transactionKey{}, d))
		}
		err = b.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			txCtx := context.WithValue(tx.Statement.Context, transactionKey{}, d)
			return d.bind(txCtx, tx, b.tenantID, fn)
		})
		if check, ok := errors.AsType[*recheck](err); ok {
			// 已经回滚，外层普通句柄和其他角色的绑定仍然有效。
			return d.bind(ctx, b.db, b.tenantID, check.check)
		}
		return err
	})
}
