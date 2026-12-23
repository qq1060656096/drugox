// Package event 是 lending 模块给其他模块用的部分：还书事件和钩子，以及读者查询。
// 其他模块（如 notice）实现 Hook，在还书的事务里写自己的表，和还书一起提交或回滚；
// 在 cmd/app/main.go 里通过 lending.Module 的参数接上。表 readers、loans 归 lending 模块管，其他模块不要直接读写。
package event

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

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
	// Returned 在还书的事务 tx 里调用：只在 tx 上读写，和还书一起提交或回滚。返回错误时整个还书回滚。
	Returned(ctx context.Context, tx *gorm.DB, ev Return) error
	// Committed 在还书的事务提交之后调用，做提交后才能做的事（如发消息）。它的失败不影响还书，要自己记日志、能补做。
	Committed(ctx context.Context, ev Return)
}

// HookFactory 用应用创建钩子，lending 模块在 Boot 里调用，这时其他模块还没有 Boot，只能用 a 的组件。
type HookFactory func(a *app.App) (Hook, error)

// ReaderExists 在 tx 上报告读者 id 是否存在。
func ReaderExists(tx *gorm.DB, id uint64) (bool, error) {
	var n int64
	if err := tx.Table("readers").Where("id = ?", id).Count(&n).Error; err != nil {
		return false, fmt.Errorf("lending: get reader %d: %w", id, err)
	}
	return n > 0, nil
}
