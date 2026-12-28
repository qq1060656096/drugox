package idb

import (
	"context"
	"database/sql"
	"sync"

	"gorm.io/gorm"
)

// binding 把 GORM 的 BeginTx 和从 ctx 取库连起来。每次借用各有一份，
// 不改连接池上的 GORM 配置。已经固定连接时，事务也必须用这条连接。
type binding struct {
	gorm.ConnPool
	db       *gorm.DB
	tenantID uint64
	name     string
	release  func()

	mu     sync.Mutex
	closed bool
	tx     *transaction
}

func (b *binding) close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	tx, release := b.tx, b.release
	b.mu.Unlock()
	// 漏掉 Rollback 的手动事务会让 sql.Conn.Close 一直等待。
	if tx != nil {
		_ = tx.Rollback()
	}
	release()
}

// database 保留调用方补上的租户、截止时间等信息。只有派生的 ctx 需要新会话。
func (b *binding) database(ctx context.Context) (*gorm.DB, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrScopeNotFound
	}
	db := b.db
	if b.tx != nil {
		db = b.tx.db
		if ctx == b.tx.parent {
			return db, nil
		}
	}
	if ctx == db.Statement.Context {
		return db, nil
	}
	return db.WithContext(ctx), nil
}

func (b *binding) inTransaction() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tx != nil
}

// BeginTx 实现 gorm.ConnPoolBeginner。GORM 的 Transaction、Begin 和单次写入的
// 默认事务都走这里，不能在连接池上另开事务。
func (b *binding) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrScopeNotFound
	}
	if b.tx != nil {
		return nil, ErrInvalidScope
	}
	var raw gorm.Tx
	var err error
	switch pool := b.ConnPool.(type) {
	case gorm.TxBeginner:
		raw, err = pool.BeginTx(ctx, opts)
	case gorm.ConnPoolBeginner:
		var conn gorm.ConnPool
		conn, err = pool.BeginTx(ctx, opts)
		if err == nil {
			var ok bool
			if raw, ok = conn.(gorm.Tx); !ok {
				if tx, ok := conn.(gorm.TxCommitter); ok {
					_ = tx.Rollback()
				}
				return nil, ErrInvalidScope
			}
		}
	default:
		return nil, gorm.ErrInvalidTransaction
	}
	if err != nil {
		return nil, err
	}
	tx := &transaction{Tx: raw, owner: b, db: b.db.WithContext(ctx), parent: ctx}
	tx.db.Statement.ConnPool = tx
	tx.db.Config.ConnPool = tx
	b.tx = tx
	return tx, nil
}

type transaction struct {
	gorm.Tx
	owner         *binding
	db            *gorm.DB
	parent        context.Context
	afterRollback []func()
	managed       bool
}

// finish 只清除自己的事务。手动提交后延迟执行的 Rollback 不能清掉下一个事务。
func (tx *transaction) finish() []func() {
	b := tx.owner
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tx != tx {
		return nil
	}
	b.tx = nil
	checks := tx.afterRollback
	tx.afterRollback = nil
	if b.closed {
		return nil
	}
	return checks
}

// Commit 提交事务并恢复普通会话。
func (tx *transaction) Commit() error {
	defer tx.finish()
	return tx.Tx.Commit()
}

// Rollback 回滚事务并恢复普通会话。
func (tx *transaction) Rollback() error {
	err := tx.Tx.Rollback()
	checks := tx.finish()
	if err == nil {
		for _, check := range checks {
			check()
		}
	}
	return err
}
