package iscope

import "context"

type recheck struct {
	error
	fn func(context.Context) error
}

func (e *recheck) Unwrap() error { return e.error }

func (e *recheck) check(ctx context.Context) error {
	if cause := e.fn(ctx); cause != nil {
		return cause
	}
	return e.error
}

// Recheck 复查写入失败的原因。唯一键冲突后有些数据库不能继续查询，
// 因此事务内的复查在回滚后进行。fn 返回 nil 时保留原错误。
func Recheck(ctx context.Context, err error, fn func(context.Context) error) error {
	active, _ := ctx.Value(activeKey{}).(*binding)
	if active == nil || active.closed.Load() {
		return ErrScopeNotFound
	}
	check := &recheck{error: err, fn: fn}
	if ctx.Value(transactionKey{}) != nil {
		return check
	}
	return check.check(ctx)
}
