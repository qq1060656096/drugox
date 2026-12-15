// Package data 实现 biz.Repo：通过 internal/infra/bizdb 读写表 readers、loans、lending_policies，
// 借出、还回一册用 book 模块的 stock 包，在同一个事务里完成；提交后删除图书的详情缓存。
package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/project/internal/module/book/stock"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/event"
)

// ErrDrill 是演练开关 lending.fail_return 打开时还书返回的错误：在提交前失败，整个还书回滚。
var ErrDrill = errors.New("lending: return failed on purpose (lending.fail_return is true)")

// DB 是业务库，模块里是 bizdb.New(a.DB)。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// Options 是 NewRepo 的可选项。
type Options struct {
	// Hooks 是还书钩子，按顺序调用。
	Hooks []event.Hook
	// FailReturn 打开时还书在调用完钩子、提交之前返回 ErrDrill，演练回滚。
	FailReturn bool
	// Log 记录提交后删除缓存失败等不影响结果的错误，为 nil 时用 slog.Default()。
	Log *slog.Logger
}

type readerRecord struct {
	ID          uint64
	Name        string
	ActiveLoans int
	CreatedAt   time.Time
}

func (readerRecord) TableName() string { return "readers" }

type loanRecord struct {
	ID         uint64
	ReaderID   uint64
	BookID     uint64
	BorrowedAt time.Time
	DueAt      time.Time
	ReturnedAt *time.Time
}

func (loanRecord) TableName() string { return "loans" }

type policyRecord struct {
	ID        uint64
	MaxLoans  int
	LoanDays  int
	UpdatedAt time.Time
}

func (policyRecord) TableName() string { return "lending_policies" }

// gormRepo 是 biz.Repo 的实现。
type gormRepo struct {
	db    DB
	cache mcache.Cache
	opts  Options
}

// NewRepo 返回在业务库 db 上存取借阅的 biz.Repo，c 是图书详情所在的缓存 bin。
func NewRepo(db DB, c mcache.Cache, opts Options) biz.Repo {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	return &gormRepo{db: db, cache: c, opts: opts}
}

// CreateReader 登记读者。
func (r *gormRepo) CreateReader(ctx context.Context, rd *biz.Reader) error {
	rec := readerRecord{Name: rd.Name, CreatedAt: now()}
	if err := r.db.Use(ctx, func(tx *gorm.DB) error { return tx.Create(&rec).Error }); err != nil {
		return fmt.Errorf("lending: create reader: %w", err)
	}
	*rd = biz.Reader(rec)
	return nil
}

// GetReader 返回读者 id。
func (r *gormRepo) GetReader(ctx context.Context, id uint64) (biz.Reader, error) {
	var rec readerRecord
	err := r.db.Use(ctx, func(tx *gorm.DB) error { return tx.First(&rec, id).Error })
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return biz.Reader{}, biz.ErrReaderNotFound
	}
	if err != nil {
		return biz.Reader{}, fmt.Errorf("lending: get reader %d: %w", id, err)
	}
	return biz.Reader(rec), nil
}

// Borrow 在一个事务里：按借阅规则给读者的借阅数加 1（带条件的 UPDATE，到上限时不加）、借出一册、写借阅记录。
// 任何一步失败整个事务回滚。提交后删除图书的详情缓存。
func (r *gormRepo) Borrow(ctx context.Context, readerID, bookID uint64) (biz.Loan, error) {
	var loan loanRecord
	err := r.db.Transaction(ctx, func(tx *gorm.DB) error {
		p, err := policy(tx)
		if err != nil {
			return err
		}
		res := tx.Exec("UPDATE readers SET active_loans = active_loans + 1 WHERE id = ? AND active_loans < ?", readerID, p.MaxLoans)
		if res.Error != nil {
			return fmt.Errorf("lending: count loans of reader %d: %w", readerID, res.Error)
		}
		if res.RowsAffected == 0 {
			var n int64
			if err := tx.Model(&readerRecord{}).Where("id = ?", readerID).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				return biz.ErrReaderNotFound
			}
			return biz.ErrLimitReached
		}
		switch err := stock.Take(tx, bookID); {
		case errors.Is(err, stock.ErrNotFound):
			return biz.ErrBookNotFound
		case errors.Is(err, stock.ErrUnavailable):
			return biz.ErrNoCopies
		case err != nil:
			return err
		}
		t := now()
		loan = loanRecord{ReaderID: readerID, BookID: bookID, BorrowedAt: t, DueAt: t.AddDate(0, 0, p.LoanDays)}
		return tx.Create(&loan).Error
	})
	if err != nil {
		return biz.Loan{}, err
	}
	r.forget(ctx, bookID)
	return biz.Loan(loan), nil
}

// Return 在一个事务里：写还书时间（只对没还的记录生效，重复还书返回 biz.ErrAlreadyReturned）、
// 读者借阅数减 1、还回一册、调用钩子的 Returned。提交后删除图书的详情缓存，再调用钩子的 Committed。
func (r *gormRepo) Return(ctx context.Context, loanID uint64) (biz.Loan, error) {
	var (
		loan loanRecord
		ev   event.Return
	)
	err := r.db.Transaction(ctx, func(tx *gorm.DB) error {
		if err := tx.First(&loan, loanID).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return biz.ErrLoanNotFound
		} else if err != nil {
			return err
		}
		t := now()
		res := tx.Model(&loanRecord{}).Where("id = ? AND returned_at IS NULL", loanID).Update("returned_at", t)
		if res.Error != nil {
			return fmt.Errorf("lending: return loan %d: %w", loanID, res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrAlreadyReturned
		}
		loan.ReturnedAt = &t
		if err := tx.Exec("UPDATE readers SET active_loans = active_loans - 1 WHERE id = ? AND active_loans > 0", loan.ReaderID).Error; err != nil {
			return err
		}
		available, err := stock.Restore(tx, loan.BookID)
		if err != nil {
			return err
		}
		ev = event.Return{LoanID: loan.ID, ReaderID: loan.ReaderID, BookID: loan.BookID, Available: available, ReturnedAt: t}
		for _, h := range r.opts.Hooks {
			if err := h.Returned(ctx, tx, ev); err != nil {
				return err
			}
		}
		if r.opts.FailReturn {
			return ErrDrill
		}
		return nil
	})
	if err != nil {
		return biz.Loan{}, err
	}
	r.forget(ctx, loan.BookID)
	for _, h := range r.opts.Hooks {
		h.Committed(ctx, ev)
	}
	return biz.Loan(loan), nil
}

// Loans 返回读者的借阅记录。
func (r *gormRepo) Loans(ctx context.Context, readerID uint64, activeOnly bool) ([]biz.Loan, error) {
	var recs []loanRecord
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		q := tx.Where("reader_id = ?", readerID)
		if activeOnly {
			q = q.Where("returned_at IS NULL")
		}
		return q.Order("id DESC").Find(&recs).Error
	})
	if err != nil {
		return nil, fmt.Errorf("lending: list loans: %w", err)
	}
	loans := make([]biz.Loan, len(recs))
	for i, rec := range recs {
		loans[i] = biz.Loan(rec)
	}
	return loans, nil
}

// Policy 返回借阅规则。
func (r *gormRepo) Policy(ctx context.Context) (biz.Policy, error) {
	var p biz.Policy
	err := r.db.Use(ctx, func(tx *gorm.DB) (err error) { p, err = policy(tx); return err })
	return p, err
}

// SetPolicy 修改借阅规则（表里只有一行，ID 为 1）。
func (r *gormRepo) SetPolicy(ctx context.Context, p *biz.Policy) error {
	rec := policyRecord{ID: 1, MaxLoans: p.MaxLoans, LoanDays: p.LoanDays, UpdatedAt: now()}
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, UpdateAll: true}).Create(&rec).Error
	})
	if err != nil {
		return fmt.Errorf("lending: set policy: %w", err)
	}
	p.UpdatedAt = rec.UpdatedAt
	return nil
}

// policy 在 tx 上读借阅规则；迁移里已经插入了默认规则，读不到说明迁移没执行。
func policy(tx *gorm.DB) (biz.Policy, error) {
	var rec policyRecord
	if err := tx.First(&rec, 1).Error; err != nil {
		return biz.Policy{}, fmt.Errorf("lending: read policy (run make init): %w", err)
	}
	return biz.Policy{MaxLoans: rec.MaxLoans, LoanDays: rec.LoanDays, UpdatedAt: rec.UpdatedAt}, nil
}

// forget 在事务提交后删除图书的详情缓存；失败时只记日志：借还已经完成，缓存最多到过期时间后更新。
func (r *gormRepo) forget(ctx context.Context, bookID uint64) {
	if err := stock.Forget(ctx, r.cache, bookID); err != nil {
		r.opts.Log.ErrorContext(ctx, "delete book cache failed", "book_id", bookID, "error", err)
	}
}

// now 返回截断到毫秒的当前时间（UTC）。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
