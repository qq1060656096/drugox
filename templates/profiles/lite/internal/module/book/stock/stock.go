// Package stock 是 book 模块给其他模块（如借阅）用的库存操作：在调用方的事务里借出、还回一册，
// 提交后删除图书的详情缓存。表 books 和缓存 key 都归 book 模块管，其他模块不要直接读写。
package stock

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"
)

var (
	// ErrNotFound 表示图书不存在。
	ErrNotFound = errors.New("stock: book not found")
	// ErrUnavailable 表示没有可借的册数。
	ErrUnavailable = errors.New("stock: no copies available")
)

// CacheKey 返回图书 id 的详情在缓存 bin default 里的 key，book 模块的数据层也用它。
func CacheKey(id uint64) string { return "book:" + strconv.FormatUint(id, 10) }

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

// Forget 删除图书 id 的详情缓存。借出、还回的事务提交之后调用，之后查询详情看到的是提交后的可借册数。
func Forget(ctx context.Context, c mcache.Cache, id uint64) error {
	if err := c.Delete(ctx, CacheKey(id)); err != nil {
		return fmt.Errorf("stock: delete cache of book %d: %w", id, err)
	}
	return nil
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
