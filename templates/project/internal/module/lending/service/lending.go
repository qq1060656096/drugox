// Package service 是借阅的应用层：输入输出和校验，调用 biz.Repo。
package service

import (
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/biz"
)

// ReaderInput 是登记读者的输入。
type ReaderInput struct {
	Name string `json:"name" validate:"required,max=100"`
}

// BorrowInput 是借书的输入。
type BorrowInput struct {
	ReaderID uint64 `json:"reader_id" validate:"required"`
	BookID   uint64 `json:"book_id" validate:"required"`
}

// PolicyInput 是借阅规则。
type PolicyInput struct {
	MaxLoans int `json:"max_loans" validate:"required,min=1,max=100"`
	LoanDays int `json:"loan_days" validate:"required,min=1,max=365"`
}

// ReaderOutput 是一位读者。
type ReaderOutput struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	ActiveLoans int       `json:"active_loans"`
	CreatedAt   time.Time `json:"created_at"`
}

// LoanOutput 是一次借阅。
type LoanOutput struct {
	ID         uint64     `json:"id"`
	ReaderID   uint64     `json:"reader_id"`
	BookID     uint64     `json:"book_id"`
	BorrowedAt time.Time  `json:"borrowed_at"`
	DueAt      time.Time  `json:"due_at"`
	ReturnedAt *time.Time `json:"returned_at"`
}

// PolicyOutput 是借阅规则。
type PolicyOutput struct {
	MaxLoans  int       `json:"max_loans"`
	LoanDays  int       `json:"loan_days"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LendingService 是借阅的应用层。
type LendingService struct {
	repo biz.Repo
}

// New 返回调用 repo 的 LendingService。
func New(repo biz.Repo) *LendingService { return &LendingService{repo: repo} }

// CreateReader 登记读者。
func (s *LendingService) CreateReader(ctx context.Context, in ReaderInput) (ReaderOutput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if err := mvalid.Validate(ctx, in); err != nil {
		return ReaderOutput{}, err
	}
	r := biz.Reader{Name: in.Name}
	if err := s.repo.CreateReader(ctx, &r); err != nil {
		return ReaderOutput{}, err
	}
	return ReaderOutput(r), nil
}

// GetReader 返回读者 id。
func (s *LendingService) GetReader(ctx context.Context, id uint64) (ReaderOutput, error) {
	r, err := s.repo.GetReader(ctx, id)
	return ReaderOutput(r), err
}

// Borrow 借书。
func (s *LendingService) Borrow(ctx context.Context, in BorrowInput) (LoanOutput, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return LoanOutput{}, err
	}
	l, err := s.repo.Borrow(ctx, in.ReaderID, in.BookID)
	return LoanOutput(l), err
}

// Return 还书。
func (s *LendingService) Return(ctx context.Context, loanID uint64) (LoanOutput, error) {
	l, err := s.repo.Return(ctx, loanID)
	return LoanOutput(l), err
}

// Loans 返回读者的借阅记录，activeOnly 时只有没还的。读者不存在时返回 biz.ErrReaderNotFound。
func (s *LendingService) Loans(ctx context.Context, readerID uint64, activeOnly bool) ([]LoanOutput, error) {
	if _, err := s.repo.GetReader(ctx, readerID); err != nil {
		return nil, err
	}
	loans, err := s.repo.Loans(ctx, readerID, activeOnly)
	if err != nil {
		return nil, err
	}
	out := make([]LoanOutput, len(loans))
	for i, l := range loans {
		out[i] = LoanOutput(l)
	}
	return out, nil
}

// Policy 返回借阅规则。
func (s *LendingService) Policy(ctx context.Context) (PolicyOutput, error) {
	p, err := s.repo.Policy(ctx)
	return PolicyOutput(p), err
}

// SetPolicy 修改借阅规则。
func (s *LendingService) SetPolicy(ctx context.Context, in PolicyInput) (PolicyOutput, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return PolicyOutput{}, err
	}
	p := biz.Policy{MaxLoans: in.MaxLoans, LoanDays: in.LoanDays}
	if err := s.repo.SetPolicy(ctx, &p); err != nil {
		return PolicyOutput{}, err
	}
	return PolicyOutput(p), nil
}
