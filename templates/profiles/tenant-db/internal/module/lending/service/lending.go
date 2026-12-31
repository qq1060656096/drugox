package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/ilimit"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/biz"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/event"
)

// CreateReaderInput 是 CreateReader 的输入，由 biz.NewReader 整理和校验。
type CreateReaderInput struct {
	// Name 是读者姓名，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name"`
}

// BorrowBookInput 是 BorrowBook 的输入：哪位读者借哪本书。由 biz.LendingUsecase.BorrowBook 校验。
type BorrowBookInput struct {
	// ReaderID 是读者 ID，必填。
	ReaderID uint64 `json:"reader_id"`
	// BookID 是图书 ID，必填。
	BookID uint64 `json:"book_id"`
}

// ListLoanInput 是 ListLoan 的输入：一位读者的借阅记录。
type ListLoanInput struct {
	// ReaderID 是读者 ID。
	ReaderID uint64 `json:"reader_id"`
	// ActiveOnly 为 true 时只要没还的。
	ActiveOnly bool `json:"active_only"`
}

// UpdatePolicyInput 是 UpdatePolicy 的输入：新的借阅规则。由 biz.LendingUsecase.UpdatePolicy 校验。
type UpdatePolicyInput struct {
	// MaxLoans 是每位读者最多同时借几本，1~100。
	MaxLoans int `json:"max_loans"`
	// LoanDays 是借期（天），1~365。
	LoanDays int `json:"loan_days"`
}

// ReaderOutput 是返回给调用方的一位读者，CreateReader、GetReader 都返回它。
type ReaderOutput struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	ActiveLoans int       `json:"active_loans"`
	CreatedAt   time.Time `json:"created_at"`
}

// LoanOutput 是返回给调用方的一次借阅，BorrowBook、ReturnBook 都返回它。
type LoanOutput struct {
	ID         uint64     `json:"id"`
	ReaderID   uint64     `json:"reader_id"`
	BookID     uint64     `json:"book_id"`
	BorrowedAt time.Time  `json:"borrowed_at"`
	DueAt      time.Time  `json:"due_at"`
	ReturnedAt *time.Time `json:"returned_at"`
}

// PolicyOutput 是返回给调用方的借阅规则，GetPolicy、UpdatePolicy 都返回它。
type PolicyOutput struct {
	MaxLoans  int       `json:"max_loans"`
	LoanDays  int       `json:"loan_days"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListLoanOutput 是 ListLoan 的输出：读者的借阅记录，按 ID 倒序。
type ListLoanOutput struct {
	Items []LoanOutput `json:"items"`
}

// toReaderOutput 把 biz.Reader 转成 ReaderOutput。两者字段相同，可以直接转换。
func toReaderOutput(r *biz.Reader) ReaderOutput { return ReaderOutput(*r) }

// toLoanOutput 把 biz.Loan 转成 LoanOutput。两者字段相同，可以直接转换。
func toLoanOutput(l *biz.Loan) LoanOutput { return LoanOutput(*l) }

// toPolicyOutput 把 biz.Policy 转成 PolicyOutput。两者字段相同，可以直接转换。
func toPolicyOutput(p *biz.Policy) PolicyOutput { return PolicyOutput(*p) }

// Options 是 NewLendingService 的可选项。
type Options struct {
	// MaxConcurrentWrites 是本进程同时执行的借阅写操作上限，0 不限制。
	MaxConcurrentWrites int
	// Hooks 是还书钩子，按顺序调用。
	Hooks []event.Hook
	// FailReturn 打开时还书在调用完钩子、提交之前返回 biz.ErrDrill，演练回滚。
	FailReturn bool
}

// LendingService 是借阅的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type LendingService struct {
	writes  ilimit.Slots
	tenancy idb.Tenancy
	uc      *biz.LendingUsecase
	opts    Options
}

// NewLendingService 创建 LendingService。
func NewLendingService(uc *biz.LendingUsecase, opts Options, tenancy idb.Tenancy) *LendingService {
	return &LendingService{tenancy: tenancy, uc: uc, opts: opts, writes: ilimit.New(opts.MaxConcurrentWrites)}
}

// CreateReader 登记读者，返回登记后的读者。
func (s *LendingService) CreateReader(ctx context.Context, in *CreateReaderInput) (*ReaderOutput, error) {
	release, err := s.writes.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	r, err := s.uc.CreateReader(ctx, biz.CreateReaderParams{Name: in.Name})
	if err != nil {
		return nil, err
	}
	out := toReaderOutput(r)
	return &out, nil
}

// GetReader 返回读者 id。
func (s *LendingService) GetReader(ctx context.Context, id uint64) (*ReaderOutput, error) {
	r, err := s.uc.GetReader(ctx, id)
	if err != nil {
		return nil, err
	}
	out := toReaderOutput(r)
	return &out, nil
}

// BorrowBook 借书，返回借阅记录。
func (s *LendingService) BorrowBook(ctx context.Context, in *BorrowBookInput) (*LoanOutput, error) {
	release, err := s.writes.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	var l *biz.Loan
	err = s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		l, err = s.uc.BorrowBook(txCtx, biz.BorrowBookParams{ReaderID: in.ReaderID, BookID: in.BookID})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toLoanOutput(l)
	return &out, nil
}

// ReturnBook 还借阅记录 loanID 借的书，返回还书后的借阅记录。
func (s *LendingService) ReturnBook(ctx context.Context, loanID uint64) (*LoanOutput, error) {
	release, err := s.writes.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	var l *biz.Loan
	var callbacks []event.AfterCommit
	err = s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		loan, available, err := s.uc.ReturnBook(txCtx, loanID)
		if err != nil {
			return err
		}
		l = loan
		ev := event.Return{LoanID: loan.ID, ReaderID: loan.ReaderID, BookID: loan.BookID, Available: available, ReturnedAt: *loan.ReturnedAt}
		for _, h := range s.opts.Hooks {
			after, err := event.Prepare(txCtx, h, ev)
			if err != nil {
				return err
			}
			if after != nil {
				callbacks = append(callbacks, after)
			}
		}
		if s.opts.FailReturn {
			return biz.ErrDrill
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, after := range callbacks {
		after(ctx)
	}
	out := toLoanOutput(l)
	return &out, nil
}

// ListLoan 返回读者的借阅记录。读者不存在时返回 biz.ErrReaderNotFound。
func (s *LendingService) ListLoan(ctx context.Context, in *ListLoanInput) (*ListLoanOutput, error) {
	loans, err := s.uc.ListLoan(ctx, biz.ListLoanParams{ReaderID: in.ReaderID, ActiveOnly: in.ActiveOnly})
	if err != nil {
		return nil, err
	}
	out := &ListLoanOutput{Items: make([]LoanOutput, len(loans))}
	for i, l := range loans {
		out.Items[i] = toLoanOutput(l)
	}
	return out, nil
}

// GetPolicy 返回借阅规则。
func (s *LendingService) GetPolicy(ctx context.Context) (*PolicyOutput, error) {
	p, err := s.uc.GetPolicy(ctx)
	if err != nil {
		return nil, err
	}
	out := toPolicyOutput(p)
	return &out, nil
}

// UpdatePolicy 修改借阅规则，返回修改后的规则。
func (s *LendingService) UpdatePolicy(ctx context.Context, in *UpdatePolicyInput) (*PolicyOutput, error) {
	release, err := s.writes.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	p, err := s.uc.UpdatePolicy(ctx, biz.UpdatePolicyParams{MaxLoans: in.MaxLoans, LoanDays: in.LoanDays})
	if err != nil {
		return nil, err
	}
	out := toPolicyOutput(p)
	return &out, nil
}
