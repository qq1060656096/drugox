package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/biz"
)

// record 是表 books 的一行。
type record struct {
	ID        uint64
	ISBN      string `gorm:"column:isbn"`
	Title     string
	Copies    int
	Available int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回表名 books。
func (record) TableName() string { return "books" }

// toBiz 把 record 转成 biz.Book。两者字段相同，可以直接转换。
func (rec record) toBiz() *biz.Book {
	b := biz.Book(rec)
	return &b
}

// toRecord 把 biz.Book 转成 record。两者字段相同，可以直接转换。
func toRecord(b *biz.Book) record { return record(*b) }

// bookRepo 是 biz.BookRepo 的实现：读写表 books。
type bookRepo struct {
}

// NewBookRepo 返回在当前默认库上存取的 biz.BookRepo。
func NewBookRepo() biz.BookRepo { return &bookRepo{} }

// Save 保存新书 b，册数和可借册数照 b 的存（biz.NewBook 算好的），这里只填时间：
// 在事务里先按 ISBN 查，已有时返回 *biz.DuplicateError；插入失败时再查一次，
// 别的请求刚登记了同一个 ISBN（唯一索引冲突）也返回 *biz.DuplicateError。
func (r *bookRepo) Save(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	rec := toRecord(b)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt
	err = mdb.Default.Transaction(ctx, func(ctx context.Context) error {
		tx, err := mdb.Default.DB(ctx)
		if err != nil {
			return err
		}
		if dup := duplicate(tx, b.ISBN); dup != nil {
			return dup
		}
		return tx.Create(&rec).Error
	})
	if err != nil {
		if dup := (*biz.DuplicateError)(nil); errors.As(err, &dup) {
			return nil, dup
		}
		if dup := duplicate(db, b.ISBN); dup != nil {
			return nil, dup
		}
		return nil, fmt.Errorf("book: create: %w", err)
	}
	return rec.toBiz(), nil
}

// duplicate 在 db 上查 ISBN，已存在时返回 *biz.DuplicateError，不存在或查询失败时返回 nil。db 是带着 ctx 的库或事务。
func duplicate(db *gorm.DB, isbn string) error {
	var ids []uint64
	if db.Model(&record{}).Where("isbn = ?", isbn).Limit(1).Pluck("id", &ids).Error == nil && len(ids) > 0 {
		return &biz.DuplicateError{ID: ids[0], ISBN: isbn}
	}
	return nil
}

// SaveIfAbsent 保存新书 b，和 Save 一样只填时间；用唯一索引原子去重：ISBN 已存在时什么都不做，
// 不会覆盖已有书的书名和册数。
func (r *bookRepo) SaveIfAbsent(ctx context.Context, b *biz.Book) (bool, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return false, err
	}
	rec := toRecord(b)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt
	res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return false, fmt.Errorf("book: create if absent: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

// Update 修改书名和册数，可借册数增减同样的数；新册数少于借出的册数时不改，返回 biz.ErrOnLoan。
// 读回整行返回。
func (r *bookRepo) Update(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	var rec record
	err := mdb.Default.Transaction(ctx, func(ctx context.Context) error {
		tx, err := mdb.Default.DB(ctx)
		if err != nil {
			return err
		}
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
	return rec.toBiz(), nil
}

// FindByID 返回图书 id，不存在时返回 biz.ErrNotFound。
func (r *bookRepo) FindByID(ctx context.Context, id uint64) (*biz.Book, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := find(db, id)
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// List 按 ID 倒序返回第 page 页的 size 本书和总数。
func (r *bookRepo) List(ctx context.Context, page, size int) ([]*biz.Book, int64, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := db.Model(&record{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("book: count: %w", err)
	}
	var recs []record
	if err := db.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
		return nil, 0, fmt.Errorf("book: list: %w", err)
	}
	items := make([]*biz.Book, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete 删除图书 id，有册数借出未还时不删，返回 biz.ErrOnLoan。
func (r *bookRepo) Delete(ctx context.Context, id uint64) error {
	return mdb.Default.Transaction(ctx, func(ctx context.Context) error {
		tx, err := mdb.Default.DB(ctx)
		if err != nil {
			return err
		}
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
}

// find 在 db 上读图书 id，不存在时返回 biz.ErrNotFound。db 是带着 ctx 的库或事务。
func find(db *gorm.DB, id uint64) (record, error) {
	var rec record
	err := db.First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("book: get %d: %w", id, err)
	}
	return rec, nil
}
