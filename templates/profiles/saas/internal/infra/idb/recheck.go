package idb

import (
	"context"
	"errors"
	"strings"
)

// recheck 是事务里还没复查的错误，由 Transaction 在回滚后用 resolve 复查。
type recheck struct {
	error
	fn func(context.Context) error
}

func (e *recheck) Unwrap() error { return e.error }

// resolve 执行复查，返回 Transaction 该返回的错误；err 是回调返回的错误，e 是它本身或者包在它里面。
// 查出原因时，结果和 Recheck 当时就返回这个原因一样：外面包的错误都留着，里面的写入错误换成原因。
func (e *recheck) resolve(ctx context.Context, err error) error {
	wrapped := err != error(e)
	cause := e.fn(ctx)
	switch {
	case cause == nil && wrapped:
		return err
	case cause == nil:
		return e.error
	case !wrapped:
		return cause
	}
	// fmt.Errorf 包的时候就把里面的文字写死了，所以文字也要换；写入错误里可能有手机号这类值，不能带出去
	before := e.error.Error()
	e.error = cause
	return &rechecked{error: err, text: strings.Replace(err.Error(), before, cause.Error(), 1)}
}

// rechecked 是包过的复查错误，文字里的写入错误已经换成原因。
type rechecked struct {
	error
	text string
}

func (e *rechecked) Error() string { return e.text }
func (e *rechecked) Unwrap() error { return e.error }

// Recheck 复查写入失败的原因。唯一键冲突后有些数据库不能继续查询，
// 因此事务内的复查在回滚后进行。fn 返回 nil 时保留原错误。
// Database.Transaction 靠错误链找到复查，包装错误时要用 %w。
// GORM 原生事务在 Rollback 时复查，直接返回本函数的错误，避免提前固定错误文字。
func Recheck(ctx context.Context, err error, fn func(context.Context) error) error {
	check := &recheck{error: err, fn: fn}
	d, txErr := TransactionDatabase(ctx)
	if errors.Is(txErr, ErrScopeNotFound) {
		for _, role := range []Database{Public, Business} {
			if b, lookupErr := role.lookup(ctx); lookupErr == nil && b != nil {
				return check.resolve(ctx, check)
			}
		}
		return ErrScopeNotFound
	}
	if txErr != nil {
		return txErr
	}
	b, lookupErr := d.lookup(ctx)
	if lookupErr != nil {
		return lookupErr
	}
	if b == nil {
		return ErrScopeNotFound
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	tx := b.tx
	if tx == nil || b.closed {
		return ErrScopeNotFound
	}
	if !tx.managed {
		// GORM 不把回调返回的错误传给 Rollback，只能在回滚完成后更新已返回的错误。
		tx.afterRollback = append(tx.afterRollback, func() {
			checkCtx := context.WithValue(ctx, transactionKey{}, (*transaction)(nil))
			check.error = check.resolve(checkCtx, check)
		})
	}
	return check
}
