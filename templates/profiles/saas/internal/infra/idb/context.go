package idb

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"
)

// Database 是服务和仓储使用的数据库角色。
type Database string

const (
	// Public 是公共库。
	Public Database = "public"
	// Business 是当前租户所在的业务库。
	Business Database = "business"
)

var (
	// ErrManagerNotFound 表示入口没有传入数据库管理器。
	ErrManagerNotFound = errors.New("idb: no database manager")
	// ErrScopeNotFound 表示没有借用指定的库，或者绑定已经失效。
	ErrScopeNotFound = errors.New("idb: no active scope")
	// ErrInvalidScope 表示数据库角色、租户或嵌套方式不合法。
	ErrInvalidScope = errors.New("idb: invalid scope")
)

type dbKey Database

// 平台任务按库名选库时可以没有租户，不能把格式错误的租户当成没有租户。
func optionalTenant(ctx context.Context) (uint64, error) {
	id, err := TenantID(ctx)
	if errors.Is(err, mtenant.ErrNotFound) {
		return 0, nil
	}
	return id, err
}

func (d Database) lookup(ctx context.Context) (*binding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d != Public && d != Business {
		return nil, fmt.Errorf("%w: unknown database %q", ErrInvalidScope, d)
	}
	// 事务结束后，不允许用保留下来的事务上下文访问任何库。
	if tx, _ := ctx.Value(transactionKey{}).(*transaction); tx != nil && !tx.active() {
		return nil, ErrScopeNotFound
	}
	b, _ := ctx.Value(dbKey(d)).(*binding)
	if b == nil {
		return nil, nil
	}
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return nil, ErrScopeNotFound
	}
	if d == Business {
		id, err := optionalTenant(ctx)
		if err != nil {
			return nil, err
		}
		if id != b.tenantID {
			return nil, fmt.Errorf("%w: tenant changed", ErrInvalidScope)
		}
	}
	return b, nil
}

// DB 返回当前绑定的普通会话或已开启的事务。未绑定或已经归还时返回 ErrScopeNotFound。
func (d Database) DB(ctx context.Context) (*gorm.DB, error) {
	b, err := d.lookup(ctx)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrScopeNotFound
	}
	return b.database(ctx)
}

// WithDB 返回绑定了公共库或当前租户业务库的子上下文。成功后立即 defer release()。
// 已经绑定时复用原连接和事务，内层 release 不归还外层资源。
func (d Database) WithDB(ctx context.Context) (context.Context, func(), error) {
	return d.borrow(ctx, nil, true)
}

// WithDBName 按配置中的业务库名选库，不查租户表，不改变租户身份。只接受可信的库名。
// 成功后立即 defer release()。处理多个租户时从未绑定业务库的上下文分别派生。
func (d Database) WithDBName(ctx context.Context, name string) (context.Context, func(), error) {
	if d != Business {
		return nil, nil, ErrInvalidScope
	}
	return d.borrow(ctx, &name, true)
}

func (d Database) borrow(ctx context.Context, name *string, pin bool) (context.Context, func(), error) {
	b, err := d.lookup(ctx)
	if err != nil {
		return nil, nil, err
	}
	if b != nil {
		if name != nil && *name != b.name {
			return nil, nil, fmt.Errorf("%w: database already bound", ErrInvalidScope)
		}
		return ctx, func() {}, nil
	}
	if _, ok := ctx.Value(managerKey{}).(memoryRepositories); ok && name == nil {
		return ctx, func() {}, nil
	}
	dbs, _ := ctx.Value(managerKey{}).(*mdb.Manager)
	if dbs == nil {
		return nil, nil, ErrManagerNotFound
	}
	b = &binding{}
	target := mdb.Target{Group: Group, Conn: "default"}
	if d == Business {
		b.tenantID, err = optionalTenant(ctx)
		if err != nil {
			return nil, nil, err
		}
		if name == nil {
			b.name, err = businessName(ctx, dbs)
			if err != nil {
				return nil, nil, err
			}
		} else {
			b.name = *name
		}
		target, err = locate(dbs, b.name)
		if err != nil {
			return nil, nil, err
		}
	}
	var db *gorm.DB
	release := func() {}
	if d == Public && !pin {
		// 公共库不需要切库。普通回调在事务开始前不独占连接，单连接池也能处理其他调用。
		db, err = dbs.Default()
		if err == nil {
			db = db.WithContext(ctx)
		}
	} else {
		db, release, err = dbs.Borrow(ctx, target)
	}
	if err != nil {
		return nil, nil, err
	}
	// 保留 mdb 的切库标记，修改的只是借出连接上的独立会话。
	ctx = context.WithValue(db.Statement.Context, dbKey(d), b)
	b.ConnPool, b.release, b.db = db.Statement.ConnPool, release, db.WithContext(ctx)
	b.db.Statement.ConnPool, b.db.Config.ConnPool = b, b
	return ctx, b.close, nil
}

// Use 在回调内借库，只归还本次借用的连接。向下传递回调收到的 ctx。
func (d Database) Use(ctx context.Context, fn func(context.Context) error) error {
	ctx, release, err := d.borrow(ctx, nil, false)
	if err != nil {
		return err
	}
	defer release()
	return fn(ctx)
}
