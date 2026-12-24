// Package stock 是 book 模块给其他模块（如借阅）用的库存操作：在调用方的事务里借出、还回一册。
// 表 books 归 book 模块管，其他模块不要直接读写，要改库存时调用这里的函数。
package stock

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

var (
	// ErrNotFound 表示图书不存在。
	ErrNotFound = errors.New("stock: book not found")
	// ErrUnavailable 表示没有可借的册数。
	ErrUnavailable = errors.New("stock: no copies available")
)

// Take 在事务 tx 里借出图书 id 的一册：可借册数减 1。用一条带条件的 UPDATE 完成，
// 两个请求同时借最后一册时只有一个成功。没有可借的册数返回 ErrUnavailable，图书不存在返回 ErrNotFound。
func Take(tx *gorm.DB, id uint64) error {
	res := tx.Exec("UPDATE books SET available = available - 1, updated_at = ? WHERE id = ? AND available > 0", now(), id)
	if res.Error != nil {
		return fmt.Errorf("stock: take book %d: %w", id, res.Error)
	}
	if res.RowsAffected > 0 {
		return nil
	}
	if _, err := Available(tx, id); err != nil {
		return err
	}
	return ErrUnavailable
}

// Restore 在事务 tx 里还回图书 id 的一册：可借册数加 1，返回还回之后的可借册数。
// 可借册数已经等于册数时返回错误：说明借阅记录和库存对不上。
func Restore(tx *gorm.DB, id uint64) (available int, err error) {
	res := tx.Exec("UPDATE books SET available = available + 1, updated_at = ? WHERE id = ? AND available < copies", now(), id)
	if res.Error != nil {
		return 0, fmt.Errorf("stock: restore book %d: %w", id, res.Error)
	}
	available, err = Available(tx, id)
	if err == nil && res.RowsAffected == 0 {
		err = fmt.Errorf("stock: restore book %d: all copies are already in", id)
	}
	return available, err
}

// Available 在 tx 上返回图书 id 的可借册数，图书不存在时返回 ErrNotFound。
func Available(tx *gorm.DB, id uint64) (int, error) {
	var rows []int
	if err := tx.Raw("SELECT available FROM books WHERE id = ?", id).Scan(&rows).Error; err != nil {
		return 0, fmt.Errorf("stock: get book %d: %w", id, err)
	}
	if len(rows) == 0 {
		return 0, ErrNotFound
	}
	return rows[0], nil
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
