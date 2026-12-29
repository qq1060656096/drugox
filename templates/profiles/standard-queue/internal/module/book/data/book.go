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

// toBiz 把 record 转成 biz.Book。两者字段相同，可以直接转换。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.Book {
	b := biz.Book(rec)
	b.CreatedAt, b.UpdatedAt = rec.CreatedAt.UTC(), rec.UpdatedAt.UTC()
	return &b
}

// toRecord 把 biz.Book 转成 record。两者字段相同，可以直接转换。
func toRecord(b *biz.Book) record { return record(*b) }

// bookRepo 是 biz.BookRepo 的实现：读写表 books。
type bookRepo struct {
}

// NewBookRepo 返回在当前默认库上存取的 biz.BookRepo。
func NewBookRepo() biz.BookRepo { return &bookRepo{} }

// Save 登记新书。ISBN 已登记时返回原书的 ID，不覆盖原书。
func (r *bookRepo) Save(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	rec, created, err := insertBook(db, b)
	if err != nil {
		return nil, err
	}
	if !created {
		var existing record
		if err := db.Select("id").Where("isbn = ?", b.ISBN).First(&existing).Error; err != nil {
			return nil, fmt.Errorf("book: find duplicate: %w", err)
		}
		return nil, &biz.DuplicateError{ID: existing.ID, ISBN: b.ISBN}
	}
	return rec.toBiz(), nil
}

// SaveIfAbsent 只插入未登记的书，返回是否新增。
func (r *bookRepo) SaveIfAbsent(ctx context.Context, b *biz.Book) (bool, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return false, err
	}
	_, created, err := insertBook(db, b)
	return created, err
}

// insertBook 用唯一索引去重。遇到重复 ISBN 时跳过插入，当前事务仍可查询原书。
func insertBook(db *gorm.DB, b *biz.Book) (record, bool, error) {
	rec := toRecord(b)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt
	res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "isbn"}}, DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return record{}, false, fmt.Errorf("book: create: %w", res.Error)
	}
	return rec, res.RowsAffected > 0, nil
}

// Update 修改书名和册数，可借册数增减同样的数；新册数少于借出的册数时不改，返回 biz.ErrOnLoan。
// 读回整行返回。
func (r *bookRepo) Update(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	if b.Copies == 0 {
		err = db.Exec("UPDATE books SET title = ?, updated_at = ? WHERE id = ?", b.Title, now(), b.ID).Error
	} else {
		err = db.Exec("UPDATE books SET title = ?, available = available + (? - copies), copies = ?, updated_at = ? WHERE id = ? AND available + (? - copies) >= 0",
			b.Title, b.Copies, b.Copies, now(), b.ID, b.Copies).Error
	}
	if err != nil {
		return nil, fmt.Errorf("book: update %d: %w", b.ID, err)
	}
	// 读回整行判断结果：册数没变成新值说明借出的比新册数多（MySQL 没改动时 RowsAffected 也是 0，不能用它判断）
	rec, err := find(db, b.ID)
	if err != nil {
		return nil, err
	}
	if b.Copies != 0 && rec.Copies != b.Copies {
		return nil, biz.ErrOnLoan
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
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	res := db.Where("id = ? AND available = copies", id).Delete(&record{})
	if res.Error != nil {
		return fmt.Errorf("book: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected > 0 {
		return nil
	}
	if _, err := find(db, id); err != nil {
		return err
	}
	return biz.ErrOnLoan
}

// find 在 db 上读图书 id，不存在时返回 biz.ErrNotFound。db 是带着 ctx 的库或事务。
// ID 要用 Where("id = ?", id) 传，不写成 First(&rec, id)：ID 改成字符串时，gorm 会把后一种写法里的 ID 当作 SQL 条件。
func find(db *gorm.DB, id uint64) (record, error) {
	var rec record
	err := db.Where("id = ?", id).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("book: get %d: %w", id, err)
	}
	return rec, nil
}
