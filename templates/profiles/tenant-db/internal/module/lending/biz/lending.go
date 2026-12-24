package biz

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"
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

// Reader 是读者。新读者用 NewReader 造。
type Reader struct {
	ID          uint64 // 保存时由 LendingRepo 填上
	Name        string
	ActiveLoans int // 借阅未还的数量，新读者是 0
	CreatedAt   time.Time
}

// Loan 是一次借阅，借书时由 LendingRepo 在事务里写下。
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

// LendingRepo 是借阅的存取接口（接口定义在使用方），data 包实现它：收业务对象、返回业务对象。
// 方法名照 Kratos 的仓储：Save、FindByID、List 加实体名，借书、还书是一个事务里的多步操作，用 Borrow、Return。
type LendingRepo interface {
	// SaveReader 保存新读者 r（NewReader 造的），返回保存后的读者（填上 ID 和时间）。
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

// CreateReaderParams 是 CreateReader 的参数，由 NewReader 整理和校验。
// json 标签名是校验错误里的字段名，和 HTTP 请求体的字段名一致。
type CreateReaderParams struct {
	// Name 是读者姓名，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name" validate:"required,max=100"`
}

// BorrowBookParams 是 BorrowBook 的参数：哪位读者借哪本书。
type BorrowBookParams struct {
	// ReaderID 是读者 ID，必填。
	ReaderID uint64 `json:"reader_id" validate:"required"`
	// BookID 是图书 ID，必填。
	BookID uint64 `json:"book_id" validate:"required"`
}

// ListLoanParams 是 ListLoan 的参数：一位读者的借阅记录。
type ListLoanParams struct {
	// ReaderID 是读者 ID。
	ReaderID uint64 `json:"reader_id"`
	// ActiveOnly 为 true 时只要没还的。
	ActiveOnly bool `json:"active_only"`
}

// UpdatePolicyParams 是 UpdatePolicy 的参数：新的借阅规则。
type UpdatePolicyParams struct {
	// MaxLoans 是每位读者最多同时借几本，1~100。
	MaxLoans int `json:"max_loans" validate:"required,min=1,max=100"`
	// LoanDays 是借期（天），1~365。
	LoanDays int `json:"loan_days" validate:"required,min=1,max=365"`
}

// NewReader 按 p 造一位要登记的新读者：姓名去掉首尾空白。返回的读者还没有 ID 和时间，由 LendingRepo 保存时填上。
// 姓名必填且最长 100 个字符，不合法时返回 *mvalid.Error，提示语用 ctx 里的语言翻译。
func NewReader(ctx context.Context, p CreateReaderParams) (*Reader, error) {
	p.Name = strings.TrimSpace(p.Name)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return &Reader{Name: p.Name}, nil
}

// LendingUsecase 是借阅的业务规则：登记读者时用 NewReader 整理、校验；借书、修改借阅规则的参数在这里校验；
// 借阅上限、最后一册、应还时间要对着库里的数据判断，由 LendingRepo 在事务里完成。
// 方法和 service 里调用它的方法同名：service 收 Input 的，这里收同名的 Params；service 直接收 id 的，这里也直接收 id。
type LendingUsecase struct {
	repo LendingRepo
}

// NewLendingUsecase 创建 LendingUsecase。
func NewLendingUsecase(repo LendingRepo) *LendingUsecase {
	return &LendingUsecase{repo: repo}
}

// CreateReader 登记读者：用 NewReader 整理、校验后保存，返回登记后的读者。
func (uc *LendingUsecase) CreateReader(ctx context.Context, p CreateReaderParams) (*Reader, error) {
	r, err := NewReader(ctx, p)
	if err != nil {
		return nil, err
	}
	return uc.repo.SaveReader(ctx, r)
}

// GetReader 返回读者 id，不存在时返回 ErrReaderNotFound。
func (uc *LendingUsecase) GetReader(ctx context.Context, id uint64) (*Reader, error) {
	return uc.repo.FindReaderByID(ctx, id)
}

// BorrowBook 让读者 p.ReaderID 借图书 p.BookID，返回借阅记录。参数不合法时返回 *mvalid.Error；
// 读者不存在、图书不存在、没有可借的册数、到了借阅上限时分别返回
// ErrReaderNotFound、ErrBookNotFound、ErrNoCopies、ErrLimitReached。
func (uc *LendingUsecase) BorrowBook(ctx context.Context, p BorrowBookParams) (*Loan, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return uc.repo.Borrow(ctx, p.ReaderID, p.BookID)
}

// ReturnBook 还借阅记录 loanID 借的书，返回还书后的借阅记录。记录不存在、已经还过时分别返回
// ErrLoanNotFound、ErrAlreadyReturned；演练开关打开时返回 ErrDrill，什么都不改。
func (uc *LendingUsecase) ReturnBook(ctx context.Context, loanID uint64) (*Loan, error) {
	return uc.repo.Return(ctx, loanID)
}

// ListLoan 返回读者 p.ReaderID 的借阅记录，按 ID 倒序，p.ActiveOnly 时只有没还的。读者不存在时返回 ErrReaderNotFound。
func (uc *LendingUsecase) ListLoan(ctx context.Context, p ListLoanParams) ([]*Loan, error) {
	if _, err := uc.repo.FindReaderByID(ctx, p.ReaderID); err != nil {
		return nil, err
	}
	return uc.repo.ListLoans(ctx, p.ReaderID, p.ActiveOnly)
}

// GetPolicy 返回本馆的借阅规则。
func (uc *LendingUsecase) GetPolicy(ctx context.Context) (*Policy, error) {
	return uc.repo.FindPolicy(ctx)
}

// UpdatePolicy 修改借阅规则，返回修改后的规则：每人最多借 1~100 本、借期 1~365 天，不合法时返回 *mvalid.Error；
// 已经借出的按借出时的规则，不受影响。
func (uc *LendingUsecase) UpdatePolicy(ctx context.Context, p UpdatePolicyParams) (*Policy, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return uc.repo.SavePolicy(ctx, &Policy{MaxLoans: p.MaxLoans, LoanDays: p.LoanDays})
}
