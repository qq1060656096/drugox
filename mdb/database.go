package mdb

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

// Database 是上下文中的数据库角色，和连接池的分组名、连接名相互独立。
type Database string

// Default 是应用默认库的角色。
const Default Database = "default"

// ErrDatabaseNotFound 表示入口没有绑定所需的数据库。
var ErrDatabaseNotFound = errors.New("mdb: database not bound")

type dbKey Database

// WithDB 在子上下文中绑定根句柄、固定会话或事务，不改变父上下文。
// 固定会话和事务只能在对应回调内使用。
func (d Database) WithDB(ctx context.Context, db *gorm.DB) context.Context {
	return context.WithValue(ctx, dbKey(d), db)
}

// DB 返回携带当前上下文的 GORM 会话，保留绑定的连接池或事务。
func (d Database) DB(ctx context.Context) (*gorm.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	db, _ := ctx.Value(dbKey(d)).(*gorm.DB)
	if db == nil {
		return nil, ErrDatabaseNotFound
	}
	return db.WithContext(ctx), nil
}

// Transaction 只在回调的子上下文中覆盖当前角色，提交和回滚由 GORM 处理。
func (d Database) Transaction(ctx context.Context, fn func(context.Context) error) error {
	db, err := d.DB(ctx)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return fn(d.WithDB(ctx, tx))
	})
}
