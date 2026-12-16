// Package biz 是借阅的业务层（对应 Kratos 的 biz）：业务对象、错误、存取接口 LendingRepo 和业务规则 LendingUsecase。
// 借书和还书的规则要和库存一起原子地检查和修改，写在 data 包的事务里：可借册数用带条件的 UPDATE 减 1，
// 读者借阅数也用带条件的 UPDATE 加 1，两个请求同时借最后一册时只有一个成功；中途失败时库存、读者和借阅记录一起回滚。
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
	// ErrDrill 是演练开关 lending.fail_return 打开时还书返回的错误：在提交前失败，整个还书回滚。
	ErrDrill = errors.New("lending: return failed on purpose (lending.fail_return is true)")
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

// LendingRepo 是借阅的存取接口（接口定义在使用方），data 包实现它。方法名照 Kratos 的仓储：Save、FindByID、List 加实体名，
// 借书、还书是一个事务里的多步操作，用 Borrow、Return。
type LendingRepo interface {
	// SaveReader 保存新读者 r，返回保存后的读者（填上 ID 和时间）。
	SaveReader(ctx context.Context, r *Reader) (*Reader, error)
	// FindReaderByID 返回读者 id，不存在时返回 ErrReaderNotFound。
	FindReaderByID(ctx context.Context, id uint64) (*Reader, error)
	// Borrow 让读者借一本书：检查借阅上限、借出一册、写借阅记录，在一个事务里完成。
	Borrow(ctx context.Context, readerID, bookID uint64) (*Loan, error)
	// Return 还书：写还书时间、还回一册、调用还书钩子，在一个事务里完成；已经还过时返回 ErrAlreadyReturned。
	Return(ctx context.Context, loanID uint64) (*Loan, error)
	// ListLoans 返回读者的借阅记录，activeOnly 时只有没还的，按 ID 倒序。
	ListLoans(ctx context.Context, readerID uint64, activeOnly bool) ([]*Loan, error)
	// FindPolicy 返回借阅规则。
	FindPolicy(ctx context.Context) (*Policy, error)
	// SavePolicy 保存借阅规则，返回保存后的规则（填上 UpdatedAt）；已经借出的不受影响。
	SavePolicy(ctx context.Context, p *Policy) (*Policy, error)
}

// LendingUsecase 是借阅的业务规则。方法名照 Kratos：动词加实体名，和 service 里调用它的方法同名。
type LendingUsecase struct {
	repo LendingRepo
}

// NewLendingUsecase 创建 LendingUsecase。
func NewLendingUsecase(repo LendingRepo) *LendingUsecase {
	return &LendingUsecase{repo: repo}
}

// CreateReader 登记读者 r，返回登记后的读者。
func (uc *LendingUsecase) CreateReader(ctx context.Context, r *Reader) (*Reader, error) {
	return uc.repo.SaveReader(ctx, r)
}

// GetReader 返回读者 id，不存在时返回 ErrReaderNotFound。
func (uc *LendingUsecase) GetReader(ctx context.Context, id uint64) (*Reader, error) {
	return uc.repo.FindReaderByID(ctx, id)
}

// BorrowBook 让读者 readerID 借图书 bookID，返回借阅记录。读者不存在、图书不存在、没有可借的册数、
// 到了借阅上限时分别返回 ErrReaderNotFound、ErrBookNotFound、ErrNoCopies、ErrLimitReached。
func (uc *LendingUsecase) BorrowBook(ctx context.Context, readerID, bookID uint64) (*Loan, error) {
	return uc.repo.Borrow(ctx, readerID, bookID)
}

// ReturnBook 还借阅记录 loanID 借的书，返回还书后的借阅记录。记录不存在、已经还过时分别返回
// ErrLoanNotFound、ErrAlreadyReturned；演练开关打开时返回 ErrDrill，什么都不改。
func (uc *LendingUsecase) ReturnBook(ctx context.Context, loanID uint64) (*Loan, error) {
	return uc.repo.Return(ctx, loanID)
}

// ListLoan 返回读者的借阅记录，activeOnly 时只有没还的。读者不存在时返回 ErrReaderNotFound。
func (uc *LendingUsecase) ListLoan(ctx context.Context, readerID uint64, activeOnly bool) ([]*Loan, error) {
	if _, err := uc.repo.FindReaderByID(ctx, readerID); err != nil {
		return nil, err
	}
	return uc.repo.ListLoans(ctx, readerID, activeOnly)
}

// GetPolicy 返回本馆的借阅规则。
func (uc *LendingUsecase) GetPolicy(ctx context.Context) (*Policy, error) {
	return uc.repo.FindPolicy(ctx)
}

// UpdatePolicy 修改借阅规则，返回修改后的规则；已经借出的按借出时的规则，不受影响。
func (uc *LendingUsecase) UpdatePolicy(ctx context.Context, p *Policy) (*Policy, error) {
	return uc.repo.SavePolicy(ctx, p)
}
