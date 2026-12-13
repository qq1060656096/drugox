// Package data 实现 biz.BookRepo，用 gorm 读写 SQLite 的 books 表。
// 表结构由项目 migrations/default 下的迁移管理。
package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
)

// record 是 books 表的一行。存储字段与领域字段一致时，两者可以直接转换。
type record biz.Book

// TableName 返回迁移创建的表名，不按结构体名推断。
func (record) TableName() string { return "books" }

type gormRepo struct {
	db *gorm.DB
}

// NewBookRepo 返回用 db 存取图书的 biz.BookRepo。
func NewBookRepo(db *gorm.DB) biz.BookRepo { return &gormRepo{db: db} }

// List 按 ID 倒序返回第 page 页的 size 本书，以及图书总数。
func (r *gormRepo) List(ctx context.Context, page, size int) ([]biz.Book, int64, error) {
	db := r.db.WithContext(ctx)
	var total int64
	if err := db.Model(&record{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("book: count: %w", err)
	}
	var recs []record
	if err := db.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
		return nil, 0, fmt.Errorf("book: list: %w", err)
	}
	items := make([]biz.Book, len(recs))
	for i, rec := range recs {
		items[i] = biz.Book(rec)
	}
	return items, total, nil
}

// Get 返回 ID 为 id 的图书；不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Get(ctx context.Context, id uint64) (biz.Book, error) {
	var rec record
	err := r.db.WithContext(ctx).First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return biz.Book{}, biz.ErrNotFound
	}
	if err != nil {
		return biz.Book{}, fmt.Errorf("book: get %d: %w", id, err)
	}
	return biz.Book(rec), nil
}

// InsertIfAbsent 用唯一约束原子去重，重复投递不能覆盖已经修改的书名。
func (r *gormRepo) InsertIfAbsent(ctx context.Context, item biz.ImportItem) error {
	t := now()
	rec := record{ISBN: item.ISBN, Title: item.Title, CreatedAt: t, UpdatedAt: t}
	conflict := clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoNothing: true}
	if err := r.db.WithContext(ctx).Clauses(conflict).Create(&rec).Error; err != nil {
		return fmt.Errorf("book: insert: %w", err)
	}
	return nil
}

// Update 按 ID 更新书名；SQLite 的 RETURNING 在同一条语句里返回更新后的整行。
func (r *gormRepo) Update(ctx context.Context, b *biz.Book) error {
	var rec record
	res := r.db.WithContext(ctx).Model(&rec).Clauses(clause.Returning{}).Where("id = ?", b.ID).Updates(map[string]any{
		"title": b.Title, "updated_at": now(),
	})
	if res.Error != nil {
		return fmt.Errorf("book: update %d: %w", b.ID, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	*b = biz.Book(rec)
	return nil
}

// Delete 删除 ID 为 id 的图书；不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Delete(ctx context.Context, id uint64) error {
	res := r.db.WithContext(ctx).Delete(&record{}, id)
	if res.Error != nil {
		return fmt.Errorf("book: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return nil
}

// now 统一使用毫秒精度，写入和读取的图书时间保持一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
