package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/stock"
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

// toBiz 把 record 转成 biz.Book。两者字段相同，可以直接转换。
func (rec record) toBiz() *biz.Book {
	b := biz.Book(rec)
	return &b
}

// bookRepo 是 biz.BookRepo 的实现：读写表 books，详情读过之后缓存 cacheTTL，修改、删除之后删除缓存。
type bookRepo struct {
	data *Data
}

// NewBookRepo 返回在 data 的业务库上存取、用 data 的缓存缓存详情的 biz.BookRepo。
func NewBookRepo(data *Data) biz.BookRepo { return &bookRepo{data: data} }

// Save 登记新书：在事务里先按 ISBN 查，已有时返回 *biz.DuplicateError；插入失败时再查一次，
// 别的请求刚登记了同一个 ISBN（唯一索引冲突）也返回 *biz.DuplicateError。
func (r *bookRepo) Save(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	t := now()
	rec := record{ISBN: b.ISBN, Title: b.Title, Copies: b.Copies, Available: b.Copies, CreatedAt: t, UpdatedAt: t}
	err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
		if dup := duplicate(tx, b.ISBN); dup != nil {
			return dup
		}
		return tx.Create(&rec).Error
	})
	if err != nil {
		if dup := (*biz.DuplicateError)(nil); errors.As(err, &dup) {
			return nil, dup
		}
		var dup error
		_ = r.data.db.Use(ctx, func(tx *gorm.DB) error { dup = duplicate(tx, b.ISBN); return nil })
		if dup != nil {
			return nil, dup
		}
		return nil, fmt.Errorf("book: create: %w", err)
	}
	return rec.toBiz(), nil
}

// duplicate 返回 ISBN 已存在时的 *biz.DuplicateError，不存在或查询失败时返回 nil。
func duplicate(tx *gorm.DB, isbn string) error {
	var ids []uint64
	if tx.Model(&record{}).Where("isbn = ?", isbn).Limit(1).Pluck("id", &ids).Error == nil && len(ids) > 0 {
		return &biz.DuplicateError{ID: ids[0], ISBN: isbn}
	}
	return nil
}

// SaveIfAbsent 用唯一索引原子去重：ISBN 已存在时什么都不做，不会覆盖已有书的书名和册数。
func (r *bookRepo) SaveIfAbsent(ctx context.Context, b *biz.Book) (bool, error) {
	t := now()
	rec := record{ISBN: b.ISBN, Title: b.Title, Copies: b.Copies, Available: b.Copies, CreatedAt: t, UpdatedAt: t}
	var created bool
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoNothing: true}).Create(&rec)
		created = res.RowsAffected > 0
		return res.Error
	})
	if err != nil {
		return false, fmt.Errorf("book: create if absent: %w", err)
	}
	return created, nil
}

// Update 修改书名和册数，可借册数增减同样的数；新册数少于借出的册数时不改，返回 biz.ErrOnLoan。
// 读回整行返回，删除缓存。
func (r *bookRepo) Update(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	var rec record
	err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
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
		return nil, err
	}
	if err := stock.Forget(ctx, r.data.cache, b.ID); err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID 先读缓存，没有再查库并缓存 cacheTTL；不存在时返回 biz.ErrNotFound，不缓存。
func (r *bookRepo) FindByID(ctx context.Context, id uint64) (*biz.Book, error) {
	rec, err := mcache.Remember(ctx, r.data.cache, stock.CacheKey(id), cacheTTL, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, findTimeout)
		defer cancel()
		var rec record
		err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
			var err error
			rec, err = find(tx, id)
			return err
		})
		return rec, err
	})
	if err != nil {
		return nil, idb.CacheError(err)
	}
	return rec.toBiz(), nil
}

// List 按 ID 倒序返回第 page 页的 size 本书和总数，不走缓存。
func (r *bookRepo) List(ctx context.Context, page, size int) ([]*biz.Book, int64, error) {
	var total int64
	var recs []record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Model(&record{}).Count(&total).Error; err != nil {
			return err
		}
		return tx.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error
	})
	if err != nil {
		return nil, 0, fmt.Errorf("book: list: %w", err)
	}
	items := make([]*biz.Book, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete 删除图书 id，有册数借出未还时不删，返回 biz.ErrOnLoan；删除后删除缓存。
func (r *bookRepo) Delete(ctx context.Context, id uint64) error {
	err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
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
	return stock.Forget(ctx, r.data.cache, id)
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
