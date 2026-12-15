// Package biz 是借阅的业务对象、错误和存取接口。借书和还书的规则要和库存一起原子地检查和修改，
// 写在 data 包的事务里：可借册数用带条件的 UPDATE 减 1，读者借阅数也用带条件的 UPDATE 加 1，
// 两个请求同时借最后一册时只有一个成功；中途失败时库存、读者和借阅记录一起回滚。
package biz

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrReaderNotFound 表示读者不存在。
	ErrReaderNotFound = errors.New("lending: reader not found")
	// ErrBookNotFound 表示图书不存在。
	ErrBookNotFound = errors.New("lending: book not found")
	// ErrNoCopies 表示这本书没有可借的册数。
	ErrNoCopies = errors.New("lending: no copies available")
	// ErrLimitReached 表示读者借阅未还的数量已经达到借阅规则的上限。
	ErrLimitReached = errors.New("lending: loan limit reached")
	// ErrLoanNotFound 表示借阅记录不存在。
	ErrLoanNotFound = errors.New("lending: loan not found")
	// ErrAlreadyReturned 表示这次借阅已经还过了。
	ErrAlreadyReturned = errors.New("lending: loan already returned")
)

// Reader 是读者。
type Reader struct {
	ID          uint64
	Name        string
	ActiveLoans int // 借阅未还的数量
	CreatedAt   time.Time
}

// Loan 是一次借阅。
type Loan struct {
	ID         uint64
	ReaderID   uint64
	BookID     uint64
	BorrowedAt time.Time
	DueAt      time.Time  // 应还时间：借出时间加借阅规则的借期
	ReturnedAt *time.Time // 还书时间，没还时为 nil
}

// Policy 是本馆的借阅规则，存在业务库里：多租户项目里每个馆（租户）一份。
type Policy struct {
	MaxLoans  int // 每位读者最多同时借几本
	LoanDays  int // 借期（天）
	UpdatedAt time.Time
}

// Repo 是借阅的存取接口，data 包实现它。
type Repo interface {
	// CreateReader 登记读者 r，填上 ID 和时间。
	CreateReader(ctx context.Context, r *Reader) error
	// GetReader 返回读者 id，不存在时返回 ErrReaderNotFound。
	GetReader(ctx context.Context, id uint64) (Reader, error)
	// Borrow 让读者借一本书：检查借阅上限、借出一册、写借阅记录，在一个事务里完成。
	Borrow(ctx context.Context, readerID, bookID uint64) (Loan, error)
	// Return 还书：写还书时间、还回一册、调用还书钩子，在一个事务里完成；已经还过时返回 ErrAlreadyReturned。
	Return(ctx context.Context, loanID uint64) (Loan, error)
	// Loans 返回读者的借阅记录，activeOnly 时只有没还的，按 ID 倒序。
	Loans(ctx context.Context, readerID uint64, activeOnly bool) ([]Loan, error)
	// Policy 返回借阅规则。
	Policy(ctx context.Context) (Policy, error)
	// SetPolicy 修改借阅规则，已经借出的不受影响。
	SetPolicy(ctx context.Context, p *Policy) error
}
