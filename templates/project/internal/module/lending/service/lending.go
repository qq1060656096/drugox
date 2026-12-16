// Package service 是借阅的应用层（对应 Kratos 的 service）：各入口共用的请求和返回类型，校验请求，调用 biz.LendingUsecase。
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 BorrowBook，收 *BorrowBookRequest、
// 返回 *BorrowBookReply；嵌入的 Reader、Loan、Policy 在 JSON 里平铺。
package service

import (
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/biz"
)

// CreateReaderRequest 是 CreateReader 的请求。
type CreateReaderRequest struct {
	// Name 是读者姓名，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name" validate:"required,max=100"`
}

// GetReaderRequest 是 GetReader 的请求。
type GetReaderRequest struct {
	// ID 是读者 ID。
	ID uint64 `json:"id"`
}

// BorrowBookRequest 是 BorrowBook 的请求。
type BorrowBookRequest struct {
	ReaderID uint64 `json:"reader_id" validate:"required"`
	BookID   uint64 `json:"book_id" validate:"required"`
}

// ReturnBookRequest 是 ReturnBook 的请求。
type ReturnBookRequest struct {
	// LoanID 是借阅记录 ID。
	LoanID uint64 `json:"loan_id"`
}

// ListLoanRequest 是 ListLoan 的请求：一位读者的借阅记录。
type ListLoanRequest struct {
	// ReaderID 是读者 ID。
	ReaderID uint64 `json:"reader_id"`
	// ActiveOnly 为 true 时只要没还的。
	ActiveOnly bool `json:"active_only"`
}

// GetPolicyRequest 是 GetPolicy 的请求，没有参数。
type GetPolicyRequest struct{}

// UpdatePolicyRequest 是 UpdatePolicy 的请求：新的借阅规则。
type UpdatePolicyRequest struct {
	MaxLoans int `json:"max_loans" validate:"required,min=1,max=100"`
	LoanDays int `json:"loan_days" validate:"required,min=1,max=365"`
}

// Reader 是返回给调用方的一位读者。
type Reader struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	ActiveLoans int       `json:"active_loans"`
	CreatedAt   time.Time `json:"created_at"`
}

// Loan 是返回给调用方的一次借阅。
type Loan struct {
	ID         uint64     `json:"id"`
	ReaderID   uint64     `json:"reader_id"`
	BookID     uint64     `json:"book_id"`
	BorrowedAt time.Time  `json:"borrowed_at"`
	DueAt      time.Time  `json:"due_at"`
	ReturnedAt *time.Time `json:"returned_at"`
}

// Policy 是返回给调用方的借阅规则。
type Policy struct {
	MaxLoans  int       `json:"max_loans"`
	LoanDays  int       `json:"loan_days"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CreateReaderReply 是 CreateReader 的返回：登记后的读者。
type CreateReaderReply struct {
	Reader
}

// GetReaderReply 是 GetReader 的返回：一位读者。
type GetReaderReply struct {
	Reader
}

// BorrowBookReply 是 BorrowBook 的返回：借阅记录。
type BorrowBookReply struct {
	Loan
}

// ReturnBookReply 是 ReturnBook 的返回：还书后的借阅记录。
type ReturnBookReply struct {
	Loan
}

// ListLoanReply 是 ListLoan 的返回：读者的借阅记录，按 ID 倒序。
type ListLoanReply struct {
	Items []Loan `json:"items"`
}

// GetPolicyReply 是 GetPolicy 的返回：借阅规则。
type GetPolicyReply struct {
	Policy
}

// UpdatePolicyReply 是 UpdatePolicy 的返回：修改后的借阅规则。
type UpdatePolicyReply struct {
	Policy
}

// LendingService 是借阅的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type LendingService struct {
	uc *biz.LendingUsecase
}

// NewLendingService 创建 LendingService。
func NewLendingService(uc *biz.LendingUsecase) *LendingService {
	return &LendingService{uc: uc}
}

// CreateReader 登记读者。
func (s *LendingService) CreateReader(ctx context.Context, req *CreateReaderRequest) (*CreateReaderReply, error) {
	in := *req // 不修改调用方的请求
	in.Name = strings.TrimSpace(in.Name)
	if err := mvalid.Validate(ctx, in); err != nil {
		return nil, err
	}
	r, err := s.uc.CreateReader(ctx, &biz.Reader{Name: in.Name})
	if err != nil {
		return nil, err
	}
	return &CreateReaderReply{Reader: Reader(*r)}, nil
}

// GetReader 返回一位读者。
func (s *LendingService) GetReader(ctx context.Context, req *GetReaderRequest) (*GetReaderReply, error) {
	r, err := s.uc.GetReader(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	return &GetReaderReply{Reader: Reader(*r)}, nil
}

// BorrowBook 借书。
func (s *LendingService) BorrowBook(ctx context.Context, req *BorrowBookRequest) (*BorrowBookReply, error) {
	if err := mvalid.Validate(ctx, req); err != nil {
		return nil, err
	}
	l, err := s.uc.BorrowBook(ctx, req.ReaderID, req.BookID)
	if err != nil {
		return nil, err
	}
	return &BorrowBookReply{Loan: Loan(*l)}, nil
}

// ReturnBook 还书。
func (s *LendingService) ReturnBook(ctx context.Context, req *ReturnBookRequest) (*ReturnBookReply, error) {
	l, err := s.uc.ReturnBook(ctx, req.LoanID)
	if err != nil {
		return nil, err
	}
	return &ReturnBookReply{Loan: Loan(*l)}, nil
}

// ListLoan 返回读者的借阅记录。读者不存在时返回 biz.ErrReaderNotFound。
func (s *LendingService) ListLoan(ctx context.Context, req *ListLoanRequest) (*ListLoanReply, error) {
	loans, err := s.uc.ListLoan(ctx, req.ReaderID, req.ActiveOnly)
	if err != nil {
		return nil, err
	}
	reply := &ListLoanReply{Items: make([]Loan, len(loans))}
	for i, l := range loans {
		reply.Items[i] = Loan(*l)
	}
	return reply, nil
}

// GetPolicy 返回借阅规则。
func (s *LendingService) GetPolicy(ctx context.Context, _ *GetPolicyRequest) (*GetPolicyReply, error) {
	p, err := s.uc.GetPolicy(ctx)
	if err != nil {
		return nil, err
	}
	return &GetPolicyReply{Policy: Policy(*p)}, nil
}

// UpdatePolicy 修改借阅规则。
func (s *LendingService) UpdatePolicy(ctx context.Context, req *UpdatePolicyRequest) (*UpdatePolicyReply, error) {
	if err := mvalid.Validate(ctx, req); err != nil {
		return nil, err
	}
	p, err := s.uc.UpdatePolicy(ctx, &biz.Policy{MaxLoans: req.MaxLoans, LoanDays: req.LoanDays})
	if err != nil {
		return nil, err
	}
	return &UpdatePolicyReply{Policy: Policy(*p)}, nil
}
