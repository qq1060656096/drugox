package data

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

var (
	// ErrStockNotFound 表示图书不存在。
	ErrStockNotFound = errors.New("stock: book not found")
	// ErrStockUnavailable 表示没有可借的册数。
	ErrStockUnavailable = errors.New("stock: no copies available")
)

// Take 在调用方的事务里借出图书 id 的一册：可借册数减 1。用一条带条件的 UPDATE 完成，
// 两个请求同时借最后一册时只有一个成功。没有可借的册数返回 ErrStockUnavailable，图书不存在返回 ErrStockNotFound。
func Take(ctx context.Context, id uint64) error {
	tx, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	res := tx.Exec("UPDATE books SET available = available - 1, updated_at = ? WHERE id = ? AND available > 0", now(), id)
	if res.Error != nil {
		return fmt.Errorf("stock: take book %d: %w", id, res.Error)
	}
	if res.RowsAffected > 0 {
		return nil
	}
	if _, err := availableCopies(tx, id); err != nil {
		return err
	}
	return ErrStockUnavailable
}

// Restore 在调用方的事务里还回图书 id 的一册：可借册数加 1，返回还回之后的可借册数。
// 可借册数已经等于册数时返回错误：说明借阅记录和库存对不上。
func Restore(ctx context.Context, id uint64) (available int, err error) {
	tx, err := mdb.Default.DB(ctx)
	if err != nil {
		return 0, err
	}
	res := tx.Exec("UPDATE books SET available = available + 1, updated_at = ? WHERE id = ? AND available < copies", now(), id)
	if res.Error != nil {
		return 0, fmt.Errorf("stock: restore book %d: %w", id, res.Error)
	}
	available, err = availableCopies(tx, id)
	if err == nil && res.RowsAffected == 0 {
		err = fmt.Errorf("stock: restore book %d: all copies are already in", id)
	}
	return available, err
}

// Available 在当前库上返回图书 id 的可借册数，图书不存在时返回 ErrStockNotFound。
func Available(ctx context.Context, id uint64) (int, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return 0, err
	}
	return availableCopies(db, id)
}

func availableCopies(tx *gorm.DB, id uint64) (int, error) {
	var rows []int
	if err := tx.Raw("SELECT available FROM books WHERE id = ?", id).Scan(&rows).Error; err != nil {
		return 0, fmt.Errorf("stock: get book %d: %w", id, err)
	}
	if len(rows) == 0 {
		return 0, ErrStockNotFound
	}
	return rows[0], nil
}
