package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/stock"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/biz"
)

type readerRecord struct {
	ID          uint64
	Name        string
	ActiveLoans int
	CreatedAt   time.Time
}

// TableName 返回表名 readers。
func (readerRecord) TableName() string { return "readers" }

// toBiz 把 readerRecord 转成 biz.Reader。有的驱动按本地时区返回时间，这里和下面的转换都换成 UTC。
func (rec readerRecord) toBiz() *biz.Reader {
	r := biz.Reader(rec)
	r.CreatedAt = rec.CreatedAt.UTC()
	return &r
}

type loanRecord struct {
	ID         uint64
	ReaderID   uint64
	BookID     uint64
	BorrowedAt time.Time
	DueAt      time.Time
	ReturnedAt *time.Time
}

// TableName 返回表名 loans。
func (loanRecord) TableName() string { return "loans" }

func (rec loanRecord) toBiz() *biz.Loan {
	l := biz.Loan(rec)
	l.BorrowedAt, l.DueAt = rec.BorrowedAt.UTC(), rec.DueAt.UTC()
	if rec.ReturnedAt != nil {
		at := rec.ReturnedAt.UTC()
		l.ReturnedAt = &at
	}
	return &l
}

type policyRecord struct {
	ID        uint64
	MaxLoans  int
	LoanDays  int
	UpdatedAt time.Time
}

// TableName 返回表名 lending_policies。
func (policyRecord) TableName() string { return "lending_policies" }

func (rec policyRecord) toBiz() *biz.Policy {
	return &biz.Policy{MaxLoans: rec.MaxLoans, LoanDays: rec.LoanDays, UpdatedAt: rec.UpdatedAt.UTC()}
}

// lendingRepo 是 biz.LendingRepo 的实现。
type lendingRepo struct{}

// NewLendingRepo 返回在当前默认库上存取借阅的 biz.LendingRepo。
func NewLendingRepo() biz.LendingRepo {
	return &lendingRepo{}
}

// SaveReader 登记读者。
func (r *lendingRepo) SaveReader(ctx context.Context, rd *biz.Reader) (*biz.Reader, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	rec := readerRecord{Name: rd.Name, CreatedAt: now()}
	if err := db.Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("lending: create reader: %w", err)
	}
	return rec.toBiz(), nil
}

// FindReaderByID 返回读者 id。
func (r *lendingRepo) FindReaderByID(ctx context.Context, id uint64) (*biz.Reader, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	var rec readerRecord
	err = db.Where("id = ?", id).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrReaderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lending: get reader %d: %w", id, err)
	}
	return rec.toBiz(), nil
}

// Borrow 在 service 开启的事务里按借阅规则给读者的借阅数加 1（带条件的 UPDATE，到上限时不加）、借出一册、写借阅记录。
// 任何一步失败整个事务回滚。
func (r *lendingRepo) Borrow(ctx context.Context, readerID, bookID uint64) (*biz.Loan, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	p, err := policy(db)
	if err != nil {
		return nil, err
	}
	res := db.Exec("UPDATE readers SET active_loans = active_loans + 1 WHERE id = ? AND active_loans < ?", readerID, p.MaxLoans)
	if res.Error != nil {
		return nil, fmt.Errorf("lending: count loans of reader %d: %w", readerID, res.Error)
	}
	if res.RowsAffected == 0 {
		ok, err := ReaderExists(ctx, readerID)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, biz.ErrReaderNotFound
		}
		return nil, biz.ErrLimitReached
	}
	switch err := stock.Take(ctx, bookID); {
	case errors.Is(err, stock.ErrNotFound):
		return nil, biz.ErrBookNotFound
	case errors.Is(err, stock.ErrUnavailable):
		return nil, biz.ErrNoCopies
	case err != nil:
		return nil, err
	}
	t := now()
	loan := loanRecord{ReaderID: readerID, BookID: bookID, BorrowedAt: t, DueAt: t.AddDate(0, 0, p.LoanDays)}
	if err := db.Create(&loan).Error; err != nil {
		return nil, err
	}
	return loan.toBiz(), nil
}

// Return 写还书时间、更新借阅数并归还一册，返回借阅记录和归还后的可借册数。
func (r *lendingRepo) Return(ctx context.Context, loanID uint64) (*biz.Loan, int, error) {
	var loan loanRecord
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, 0, err
	}
	if err := db.Where("id = ?", loanID).First(&loan).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, biz.ErrLoanNotFound
	} else if err != nil {
		return nil, 0, err
	}
	t := now()
	res := db.Model(&loanRecord{}).Where("id = ? AND returned_at IS NULL", loanID).Update("returned_at", t)
	if res.Error != nil {
		return nil, 0, fmt.Errorf("lending: return nil, 0, loan %d: %w", loanID, res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, 0, biz.ErrAlreadyReturned
	}
	loan.ReturnedAt = &t
	if err := db.Exec("UPDATE readers SET active_loans = active_loans - 1 WHERE id = ? AND active_loans > 0", loan.ReaderID).Error; err != nil {
		return nil, 0, err
	}
	available, err := stock.Restore(ctx, loan.BookID)
	if err != nil {
		return nil, 0, err
	}
	return loan.toBiz(), available, nil
}

// ListLoans 返回读者的借阅记录。
func (r *lendingRepo) ListLoans(ctx context.Context, readerID uint64, activeOnly bool) ([]*biz.Loan, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	q := db.Where("reader_id = ?", readerID)
	if activeOnly {
		q = q.Where("returned_at IS NULL")
	}
	var recs []loanRecord
	if err := q.Order("id DESC").Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("lending: list loans: %w", err)
	}
	loans := make([]*biz.Loan, len(recs))
	for i, rec := range recs {
		loans[i] = rec.toBiz()
	}
	return loans, nil
}

// FindPolicy 返回借阅规则。
func (r *lendingRepo) FindPolicy(ctx context.Context) (*biz.Policy, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	p, err := policy(db)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SavePolicy 修改借阅规则（表里只有一行，ID 为 1）。
func (r *lendingRepo) SavePolicy(ctx context.Context, p *biz.Policy) (*biz.Policy, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return nil, err
	}
	rec := policyRecord{ID: 1, MaxLoans: p.MaxLoans, LoanDays: p.LoanDays, UpdatedAt: now()}
	// 列出要更新的列，不用 UpdateAll：它让 gorm 把 updated_at 写成自己取的当前时间，和返回的不一样
	err = db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"max_loans", "loan_days", "updated_at"}),
	}).Create(&rec).Error
	if err != nil {
		return nil, fmt.Errorf("lending: set policy: %w", err)
	}
	return rec.toBiz(), nil
}

// policy 在 db 上读借阅规则，db 是已经带上 ctx 的库或事务；迁移里已经插入了默认规则，读不到说明迁移没执行。
func policy(db *gorm.DB) (biz.Policy, error) {
	var rec policyRecord
	if err := db.Where("id = ?", 1).First(&rec).Error; err != nil {
		return biz.Policy{}, fmt.Errorf("lending: read policy (run make init): %w", err)
	}
	return *rec.toBiz(), nil
}

// ReaderExists 报告当前库里是否有读者 id。
func ReaderExists(ctx context.Context, id uint64) (bool, error) {
	db, err := mdb.Default.DB(ctx)
	if err != nil {
		return false, err
	}
	var n int64
	if err := db.Model(&readerRecord{}).Where("id = ?", id).Count(&n).Error; err != nil {
		return false, fmt.Errorf("lending: get reader %d: %w", id, err)
	}
	return n > 0, nil
}
