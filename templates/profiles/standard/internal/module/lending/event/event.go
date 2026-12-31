// Package event 是 lending 模块给其他模块用的部分：还书事件和钩子。
// 其他模块（如 notice）实现 Hook，在还书的事务里写自己的表，和还书一起提交或回滚；
// 在 cmd/app/main.go 里通过 lending.Module 的参数接上。表 readers、loans 归 lending 模块管，其他模块不要直接读写。
package event

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/app"
)

// Return 是一次还书。
type Return struct {
	// LoanID 是借阅记录 ID。
	LoanID uint64
	// ReaderID 是读者 ID。
	ReaderID uint64
	// BookID 是图书 ID。
	BookID uint64
	// Available 是还回之后这本书的可借册数：为 1 表示从 0 变成了可借。
	Available int
	// ReturnedAt 是还书时间（UTC）。
	ReturnedAt time.Time
}

// Hook 是还书的钩子。
type Hook interface {
	// Returned 在还书事务中调用，向下传递 ctx 即可参与该事务，和还书一起提交或回滚。返回错误时整个还书回滚。
	Returned(ctx context.Context, ev Return) error
	// Committed 在还书的事务提交之后调用，做提交后才能做的事（如发消息）。它的失败不影响还书，要自己记日志、能补做。
	Committed(ctx context.Context, ev Return)
}

// AfterCommit 在提交成功后接收外层上下文，不能保留事务上下文或数据库句柄。
type AfterCommit func(context.Context)

// PreparedHook 允许钩子在事务里准备本次还书独有的回调。实现后由 PrepareReturn 代替原来的两步调用。
type PreparedHook interface {
	Hook
	PrepareReturn(ctx context.Context, ev Return) (AfterCommit, error)
}

// Prepare 在还书事务里执行钩子。普通钩子仍依次调用 Returned 和 Committed。
func Prepare(ctx context.Context, h Hook, ev Return) (AfterCommit, error) {
	if prepared, ok := h.(PreparedHook); ok {
		return prepared.PrepareReturn(ctx, ev)
	}
	if err := h.Returned(ctx, ev); err != nil {
		return nil, err
	}
	return func(outer context.Context) { h.Committed(outer, ev) }, nil
}

// HookFactory 用应用创建钩子，lending 模块在 Boot 里调用，这时其他模块还没有 Boot，只能用 a 的组件。
type HookFactory func(a *app.App) (Hook, error)
