// Package biz 是馆藏的业务规则：图书、ISBN 的规范化和校验、存取接口。不依赖 HTTP、数据库和缓存。
package biz

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrNotFound 表示图书不存在。
	ErrNotFound = errors.New("book: not found")
	// ErrOnLoan 表示有册数借出未还，不能删除图书，也不能把册数改得比借出的还少。
	ErrOnLoan = errors.New("book: copies are on loan")
)

// DuplicateError 表示馆内已经有这个 ISBN 的图书，ID 是那本书。登记不会覆盖它。
type DuplicateError struct {
	// ID 是已有图书的 ID。
	ID uint64
	// ISBN 是规范化后的 ISBN。
	ISBN string
}

// Error 返回错误说明。
func (e *DuplicateError) Error() string {
	return fmt.Sprintf("book: isbn %s already registered as book %d", e.ISBN, e.ID)
}

// Book 是馆内的一本书（一个 ISBN），可以有多册。
type Book struct {
	// ID 是图书 ID，登记时由 BookRepo 填上。
	ID uint64
	// ISBN 是规范化后的 13 位 ISBN（见 NormalizeISBN），馆内唯一，登记后不能修改。
	ISBN string
	// Title 是书名。
	Title string
	// Copies 是馆藏册数。
	Copies int
	// Available 是可借册数：Copies 减去借出未还的册数。
	Available int
	// CreatedAt 是登记时间。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间（包括借出、还回）。
	UpdatedAt time.Time
}

// NormalizeISBN 去掉 ISBN 里的空格和连字符：978-0-13-235088-4 和 9780132350884 是同一本书。
func NormalizeISBN(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

// ValidISBN 报告规范化后的 isbn 是不是合法的 ISBN-13：13 位数字，最后一位校验码正确。
func ValidISBN(isbn string) bool {
	if len(isbn) != 13 {
		return false
	}
	sum := 0
	for i := range 13 {
		c := isbn[i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return sum%10 == 0
}

// BookRepo 是图书的存取接口，data 包实现它。按 ID 操作时图书不存在返回 ErrNotFound。
type BookRepo interface {
	// Create 登记新书 b，填上 ID 和时间；ISBN 已存在时返回 *DuplicateError，不改动已有的书。
	Create(ctx context.Context, b *Book) error
	// CreateIfAbsent 登记新书 b，ISBN 已存在时什么都不做，created 为 false。给重复投递的导入消息用。
	CreateIfAbsent(ctx context.Context, b Book) (created bool, err error)
	// List 按 ID 倒序返回第 page 页的 size 本书，以及总数。
	List(ctx context.Context, page, size int) ([]Book, int64, error)
	// Get 返回图书 id。
	Get(ctx context.Context, id uint64) (Book, error)
	// Update 修改书名和册数（b.Copies 为 0 时不改册数），可借册数随册数一起增减，
	// 并把 b 更新成修改后的整条记录；新册数少于借出的册数时返回 ErrOnLoan。
	Update(ctx context.Context, b *Book) error
	// Delete 删除图书 id；有册数借出未还时返回 ErrOnLoan。
	Delete(ctx context.Context, id uint64) error
}
