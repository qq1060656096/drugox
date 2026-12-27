package iscope

import "context"

// Value 调用有返回值的业务方法。传入 Public.Use、Business.Transaction 等方法。
// 事务提交失败时丢弃回调返回的业务结果。
func Value[T any](ctx context.Context, scope func(context.Context, func(context.Context) error) error, fn func(context.Context) (T, error)) (T, error) {
	var out T
	err := scope(ctx, func(ctx context.Context) error {
		var err error
		out, err = fn(ctx)
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return out, nil
}
