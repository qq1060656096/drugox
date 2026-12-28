package idb

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

type transactionKey struct{}

func (tx *transaction) active() bool {
	b := tx.owner
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.closed && b.tx == tx
}

// WithTx 从当前绑定上开启的 GORM 事务派生上下文。提交或回滚后子上下文失效。
// 事务仍由调用方结束。直接传原 ctx 也能在事务期间取到同一个事务。
func (d Database) WithTx(ctx context.Context, tx *gorm.DB) (context.Context, error) {
	b, err := d.lookup(ctx)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, ErrScopeNotFound
	}
	if tx == nil || tx.Statement == nil || tx.Error != nil {
		return nil, ErrInvalidScope
	}
	t, ok := tx.Statement.ConnPool.(*transaction)
	if !ok || t.owner != b || !t.active() {
		return nil, ErrInvalidScope
	}
	return context.WithValue(ctx, transactionKey{}, t), nil
}

// TransactionDatabase 返回当前事务所在的库，包括通过 GORM 直接开启的事务。
func TransactionDatabase(ctx context.Context) (Database, error) {
	var active Database
	for _, d := range []Database{Public, Business} {
		b, err := d.lookup(ctx)
		if err != nil {
			return "", err
		}
		if b == nil || !b.inTransaction() {
			continue
		}
		if active != "" {
			return "", fmt.Errorf("%w: multiple active transactions", ErrInvalidScope)
		}
		active = d
	}
	if active == "" {
		return "", fmt.Errorf("%w: transaction required", ErrScopeNotFound)
	}
	return active, nil
}

// Transaction 在指定库上开启事务，按需借库并归还。返回错误或 panic 时回滚，不允许嵌套。
func (d Database) Transaction(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(transactionKey{}) != nil {
		return fmt.Errorf("%w: nested transaction", ErrInvalidScope)
	}
	if _, err := TransactionDatabase(ctx); err == nil {
		return fmt.Errorf("%w: nested transaction", ErrInvalidScope)
	} else if !errors.Is(err, ErrScopeNotFound) {
		return err
	}
	ctx, release, err := d.WithDB(ctx)
	if err != nil {
		return err
	}
	defer release()

	if _, ok := ctx.Value(managerKey{}).(memoryRepositories); ok {
		return fn(context.WithValue(ctx, transactionKey{}, d))
	}
	db, err := d.DB(ctx)
	if err != nil {
		return err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		txCtx, err := d.WithTx(ctx, tx)
		if err != nil {
			return err
		}
		// 外层已选库时，两种上下文都能拿到这个事务会话。
		t := tx.Statement.ConnPool.(*transaction)
		t.owner.mu.Lock()
		t.db = t.db.WithContext(txCtx)
		t.managed = true
		t.owner.mu.Unlock()
		return fn(txCtx)
	})
	if check, ok := errors.AsType[*recheck](err); ok {
		return check.resolve(ctx, err)
	}
	return err
}
