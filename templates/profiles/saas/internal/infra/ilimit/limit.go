// Package ilimit 限制同一进程内同时执行的耗时操作。排队时不占用数据库连接。
package ilimit

import "context"

// Slots 是一组并发名额。零值不限制并发。
type Slots chan struct{}

// New 创建最多允许 n 个操作同时执行的名额，n 为 0 时不限制。
func New(n int) Slots {
	if n == 0 {
		return nil
	}
	return make(Slots, n)
}

// Acquire 等待一个名额。拿到名额后调用方应立即 defer 调用返回的释放函数。
func (s Slots) Acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return func() {}, nil
	}
	select {
	case s <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s
			return nil, err
		}
		return func() { <-s }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
