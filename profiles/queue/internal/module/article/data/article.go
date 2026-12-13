// Package data 实现 biz.ArticleRepo，用 gorm 读写 SQLite 的 articles 表。
// 表结构由项目 migrations/default 下的迁移管理。
package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/article/biz"
)

// record 是 articles 表的一行。存储字段与领域字段一致时，两者可以直接转换。
type record struct {
	ID        uint64
	Title     string
	Body      string
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回迁移创建的表名，不按结构体名推断。
func (record) TableName() string { return "articles" }

type gormRepo struct {
	db *gorm.DB
}

// NewArticleRepo 返回用 db 存取文章的 biz.ArticleRepo。
func NewArticleRepo(db *gorm.DB) biz.ArticleRepo { return &gormRepo{db: db} }

// List 按 ID 倒序返回第 page 页的 size 篇文章，以及文章总数。
func (r *gormRepo) List(ctx context.Context, page, size int) ([]biz.Article, int64, error) {
	db := r.db.WithContext(ctx)
	var total int64
	if err := db.Model(&record{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("article: count: %w", err)
	}
	var recs []record
	if err := db.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
		return nil, 0, fmt.Errorf("article: list: %w", err)
	}
	items := make([]biz.Article, len(recs))
	for i, rec := range recs {
		items[i] = biz.Article(rec)
	}
	return items, total, nil
}

// Get 返回 ID 为 id 的文章；不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Get(ctx context.Context, id uint64) (biz.Article, error) {
	var rec record
	err := r.db.WithContext(ctx).First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return biz.Article{}, biz.ErrNotFound
	}
	if err != nil {
		return biz.Article{}, fmt.Errorf("article: get %d: %w", id, err)
	}
	return biz.Article(rec), nil
}

// Create 插入文章，回填 ID、创建时间和修改时间。
func (r *gormRepo) Create(ctx context.Context, a *biz.Article) error {
	rec := record(*a)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt
	if err := r.db.WithContext(ctx).Create(&rec).Error; err != nil {
		return fmt.Errorf("article: create: %w", err)
	}
	*a = biz.Article(rec)
	return nil
}

// Update 按 ID 替换文章内容；SQLite 的 RETURNING 在同一条语句里返回更新后的整行。
func (r *gormRepo) Update(ctx context.Context, a *biz.Article) error {
	var rec record
	res := r.db.WithContext(ctx).Model(&rec).Clauses(clause.Returning{}).Where("id = ?", a.ID).Updates(map[string]any{
		"title": a.Title, "body": a.Body, "status": a.Status, "updated_at": now(),
	})
	if res.Error != nil {
		return fmt.Errorf("article: update %d: %w", a.ID, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	*a = biz.Article(rec)
	return nil
}

// Delete 删除 ID 为 id 的文章；不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Delete(ctx context.Context, id uint64) error {
	res := r.db.WithContext(ctx).Delete(&record{}, id)
	if res.Error != nil {
		return fmt.Errorf("article: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return nil
}

// now 统一使用毫秒精度，写入和读取的文章时间保持一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
