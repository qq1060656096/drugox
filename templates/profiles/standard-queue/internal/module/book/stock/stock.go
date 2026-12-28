// Package stock 是 book 模块给其他模块（如借阅）用的库存操作：在调用方的事务里借出、还回一册。
// 表 books 归 book 模块管，其他模块不要直接读写，要改库存时调用这里的函数。
package stock

import (
	"context"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/data"
)

var (
	// ErrNotFound 表示图书不存在。
	ErrNotFound = data.ErrStockNotFound
	// ErrUnavailable 表示没有可借的册数。
	ErrUnavailable = data.ErrStockUnavailable
)

// Take 在调用方的事务里借出一册。
func Take(ctx context.Context, id uint64) error { return data.Take(ctx, id) }

// Restore 在调用方的事务里还回一册并返回可借册数。
func Restore(ctx context.Context, id uint64) (int, error) { return data.Restore(ctx, id) }

// Available 返回图书的可借册数。
func Available(ctx context.Context, id uint64) (int, error) { return data.Available(ctx, id) }
