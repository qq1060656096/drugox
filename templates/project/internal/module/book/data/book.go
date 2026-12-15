// Package data 实现 biz.BookRepo：通过 internal/infra/bizdb 读写表 books，详情读缓存 bin default。
package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/stock"
)

const (
	// cacheTTL 是一本书的详情在缓存里保留的时间。
	cacheTTL = 5 * time.Minute
	// findTimeout 是没命中缓存时查库的超时时间（mcache.Remember 传给查库函数的 ctx 不随请求取消）。
	findTimeout = 5 * time.Second
)

// record 是表 books 的一行，也是缓存里的格式（JSON）。
type record struct {
	ID        uint64    `json:"id"`
	ISBN      string    `json:"isbn" gorm:"column:isbn"`
	Title     string    `json:"title"`
	Copies    int       `json:"copies"`
	Available int       `json:"available"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 返回表名 books。
func (record) TableName() string { return "books" }

// DB 是业务库，模块里是 bizdb.New(a.DB)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// gormRepo 是 biz.BookRepo 的实现。
type gormRepo struct {
	db    DB
	cache mcache.Cache
}

// NewBookRepo 返回在业务库 db 上存取、用 c 缓存详情的 biz.BookRepo。
func NewBookRepo(db DB, c mcache.Cache) biz.BookRepo { return &gormRepo{db: db, cache: c} }

// Create 登记新书：在事务里先按 ISBN 查，已有时返回 *biz.DuplicateError；插入失败时再查一次，
// 别的请求刚登记了同一个 ISBN（唯一索引冲突）也返回 *biz.DuplicateError。
func (r *gormRepo) Create(ctx context.Context, b *biz.Book) error {
	t := now()
	rec := record{ISBN: b.ISBN, Title: b.Title, Copies: b.Copies, Available: b.Copies, CreatedAt: t, UpdatedAt: t}
	err := r.db.Transaction(ctx, func(tx *gorm.DB) error {
		if dup := duplicate(tx, b.ISBN); dup != nil {
			return dup
		}
		return tx.Create(&rec).Error
	})
	if err != nil {
		if dup := (*biz.DuplicateError)(nil); errors.As(err, &dup) {
			return dup
		}
		var dup error
		_ = r.db.Use(ctx, func(tx *gorm.DB) error { dup = duplicate(tx, b.ISBN); return nil })
		if dup != nil {
			return dup
		}
		return fmt.Errorf("book: create: %w", err)
	}
	*b = biz.Book(rec)
	return nil
}

// duplicate 返回 ISBN 已存在时的 *biz.DuplicateError，不存在或查询失败时返回 nil。
func duplicate(tx *gorm.DB, isbn string) error {
	var ids []uint64
	if tx.Model(&record{}).Where("isbn = ?", isbn).Limit(1).Pluck("id", &ids).Error == nil && len(ids) > 0 {
		return &biz.DuplicateError{ID: ids[0], ISBN: isbn}
	}
	return nil
}

// CreateIfAbsent 用唯一索引原子去重：ISBN 已存在时什么都不做，不会覆盖已有书的书名和册数。
func (r *gormRepo) CreateIfAbsent(ctx context.Context, b biz.Book) (bool, error) {
	t := now()
	rec := record{ISBN: b.ISBN, Title: b.Title, Copies: b.Copies, Available: b.Copies, CreatedAt: t, UpdatedAt: t}
	var created bool
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoNothing: true}).Create(&rec)
		created = res.RowsAffected > 0
		return res.Error
	})
	if err != nil {
		return false, fmt.Errorf("book: create if absent: %w", err)
	}
	return created, nil
}

// List 按 ID 倒序返回第 page 页的 size 本书和总数，不走缓存。
func (r *gormRepo) List(ctx context.Context, page, size int) ([]biz.Book, int64, error) {
	var total int64
	var recs []record
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Model(&record{}).Count(&total).Error; err != nil {
			return err
		}
		return tx.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error
	})
	if err != nil {
		return nil, 0, fmt.Errorf("book: list: %w", err)
	}
	items := make([]biz.Book, len(recs))
	for i, rec := range recs {
		items[i] = biz.Book(rec)
	}
	return items, total, nil
}

// Get 先读缓存，没有再查库并缓存 cacheTTL；不存在时返回 biz.ErrNotFound，不缓存。
func (r *gormRepo) Get(ctx context.Context, id uint64) (biz.Book, error) {
	rec, err := mcache.Remember(ctx, r.cache, stock.CacheKey(id), cacheTTL, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, findTimeout)
		defer cancel()
		var rec record
		err := r.db.Use(ctx, func(tx *gorm.DB) error {
			var err error
			rec, err = find(tx, id)
			return err
		})
		return rec, err
	})
	return biz.Book(rec), err
}

// Update 修改书名和册数，可借册数增减同样的数；新册数少于借出的册数时不改，返回 biz.ErrOnLoan。
// 读回整行写进 b，删除缓存。
func (r *gormRepo) Update(ctx context.Context, b *biz.Book) error {
	var rec record
	err := r.db.Transaction(ctx, func(tx *gorm.DB) error {
		var err error
		if b.Copies == 0 {
			err = tx.Exec("UPDATE books SET title = ?, updated_at = ? WHERE id = ?", b.Title, now(), b.ID).Error
		} else {
			err = tx.Exec("UPDATE books SET title = ?, available = available + (? - copies), copies = ?, updated_at = ? WHERE id = ? AND available + (? - copies) >= 0",
				b.Title, b.Copies, b.Copies, now(), b.ID, b.Copies).Error
		}
		if err != nil {
			return fmt.Errorf("book: update %d: %w", b.ID, err)
		}
		// 读回整行判断结果：册数没变成新值说明借出的比新册数多（MySQL 没改动时 RowsAffected 也是 0，不能用它判断）
		if rec, err = find(tx, b.ID); err != nil {
			return err
		}
		if b.Copies != 0 && rec.Copies != b.Copies {
			return biz.ErrOnLoan
		}
		return nil
	})
	if err != nil {
		return err
	}
	*b = biz.Book(rec)
	return stock.Forget(ctx, r.cache, b.ID)
}

// Delete 删除图书 id，有册数借出未还时不删，返回 biz.ErrOnLoan；删除后删除缓存。
func (r *gormRepo) Delete(ctx context.Context, id uint64) error {
	err := r.db.Transaction(ctx, func(tx *gorm.DB) error {
		res := tx.Where("available = copies").Delete(&record{}, id)
		if res.Error != nil {
			return fmt.Errorf("book: delete %d: %w", id, res.Error)
		}
		if res.RowsAffected > 0 {
			return nil
		}
		if _, err := find(tx, id); err != nil {
			return err
		}
		return biz.ErrOnLoan
	})
	if err != nil {
		return err
	}
	return stock.Forget(ctx, r.cache, id)
}

// find 在 tx 上读图书 id，不读缓存；不存在时返回 biz.ErrNotFound。
func find(tx *gorm.DB, id uint64) (record, error) {
	var rec record
	err := tx.First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("book: get %d: %w", id, err)
	}
	return rec, nil
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
