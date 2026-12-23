package biz

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// recordingRepo 是只记录调用的 LendingRepo：SaveReader 记下收到的读者，Borrow 记下读者和图书的 ID，
// ListLoans 记下查询条件，SavePolicy 记下要保存的规则；noReader 为 true 时 FindReaderByID 返回 ErrReaderNotFound。
// 其他行为由 data 包的测试覆盖。
type recordingRepo struct {
	LendingRepo
	noReader bool
	readers  []Reader
	borrowed [][2]uint64
	listed   []ListLoanParams
	policies []Policy
}

func (r *recordingRepo) SaveReader(_ context.Context, rd *Reader) (*Reader, error) {
	r.readers = append(r.readers, *rd)
	return rd, nil
}

func (r *recordingRepo) FindReaderByID(_ context.Context, id uint64) (*Reader, error) {
	if r.noReader {
		return nil, ErrReaderNotFound
	}
	return &Reader{ID: id}, nil
}

func (r *recordingRepo) Borrow(_ context.Context, readerID, bookID uint64) (*Loan, error) {
	r.borrowed = append(r.borrowed, [2]uint64{readerID, bookID})
	return &Loan{ID: 1, ReaderID: readerID, BookID: bookID}, nil
}

func (r *recordingRepo) ListLoans(_ context.Context, readerID uint64, activeOnly bool) ([]*Loan, error) {
	r.listed = append(r.listed, ListLoanParams{ReaderID: readerID, ActiveOnly: activeOnly})
	return []*Loan{{ID: 1, ReaderID: readerID}}, nil
}

func (r *recordingRepo) SavePolicy(_ context.Context, p *Policy) (*Policy, error) {
	r.policies = append(r.policies, *p)
	return p, nil
}

// fieldRules 返回校验错误 err 里的各个“字段:规则”，err 不是 *mvalid.Error 时测试失败。
func fieldRules(t *testing.T, err error) []string {
	t.Helper()
	ve, ok := err.(*mvalid.Error)
	require.True(t, ok, "want *mvalid.Error, got %v", err)
	var got []string
	for _, f := range ve.Fields {
		got = append(got, f.Field+":"+f.Rule)
	}
	return got
}

// TestNewReader 检查工厂造出的新读者：姓名去掉首尾空白，没有借阅，还没有 ID 和时间；姓名不合法时报错。
func TestNewReader(t *testing.T) {
	ctx := t.Context()
	r, err := NewReader(ctx, CreateReaderParams{Name: "  Ada Lovelace  "})
	require.NoError(t, err)
	assert.Equal(t, Reader{Name: "Ada Lovelace"}, *r, "trimmed, no ID, no loans, no time yet")

	_, err = NewReader(ctx, CreateReaderParams{Name: strings.Repeat("x", 100)})
	require.NoError(t, err, "100 characters are allowed")

	for _, tt := range []struct {
		name   string
		params CreateReaderParams
		want   []string
	}{
		{"name missing", CreateReaderParams{}, []string{"name:required"}},
		{"name blank", CreateReaderParams{Name: "  "}, []string{"name:required"}},
		{"name too long", CreateReaderParams{Name: strings.Repeat("x", 101)}, []string{"name:max"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewReader(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
		})
	}
}

// TestCreateReader 检查登记读者前的整理和校验：姓名去掉首尾空白后保存，不合法时不保存。
func TestCreateReader(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewLendingUsecase(repo)
	r, err := uc.CreateReader(ctx, CreateReaderParams{Name: "  Ada Lovelace  "})
	require.NoError(t, err)
	assert.Equal(t, "Ada Lovelace", r.Name)
	assert.Equal(t, []Reader{{Name: "Ada Lovelace"}}, repo.readers)

	for _, tt := range []struct {
		name   string
		params CreateReaderParams
		want   []string
	}{
		{"name blank", CreateReaderParams{Name: "  "}, []string{"name:required"}},
		{"name too long", CreateReaderParams{Name: strings.Repeat("x", 101)}, []string{"name:max"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.CreateReader(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
		})
	}
	assert.Len(t, repo.readers, 1, "invalid readers are not saved")
}

// TestBorrowBook 检查借书前的校验：读者和图书的 ID 都必填，不合法时不借。
func TestBorrowBook(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewLendingUsecase(repo)
	l, err := uc.BorrowBook(ctx, BorrowBookParams{ReaderID: 3, BookID: 7})
	require.NoError(t, err)
	assert.Equal(t, [2]uint64{3, 7}, [2]uint64{l.ReaderID, l.BookID})
	assert.Equal(t, [][2]uint64{{3, 7}}, repo.borrowed)

	for _, tt := range []struct {
		name   string
		params BorrowBookParams
		want   []string
	}{
		{"reader missing", BorrowBookParams{BookID: 7}, []string{"reader_id:required"}},
		{"book missing", BorrowBookParams{ReaderID: 3}, []string{"book_id:required"}},
		{"both missing", BorrowBookParams{}, []string{"reader_id:required", "book_id:required"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.BorrowBook(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
		})
	}
	assert.Len(t, repo.borrowed, 1, "invalid loans are not made")
}

// TestListLoan 检查查借阅记录时把条件原样交给仓储，读者不存在时不查。
func TestListLoan(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewLendingUsecase(repo)
	loans, err := uc.ListLoan(ctx, ListLoanParams{ReaderID: 3})
	require.NoError(t, err)
	assert.Len(t, loans, 1)
	_, err = uc.ListLoan(ctx, ListLoanParams{ReaderID: 3, ActiveOnly: true})
	require.NoError(t, err)
	assert.Equal(t, []ListLoanParams{{ReaderID: 3}, {ReaderID: 3, ActiveOnly: true}}, repo.listed)

	repo.noReader = true
	_, err = uc.ListLoan(ctx, ListLoanParams{ReaderID: 999})
	require.ErrorIs(t, err, ErrReaderNotFound)
	assert.Len(t, repo.listed, 2, "loans of an unknown reader are not queried")
}

// TestUpdatePolicy 检查修改借阅规则前的校验：每人最多借 1~100 本、借期 1~365 天，不合法时不保存。
func TestUpdatePolicy(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewLendingUsecase(repo)
	p, err := uc.UpdatePolicy(ctx, UpdatePolicyParams{MaxLoans: 1, LoanDays: 1})
	require.NoError(t, err)
	assert.Equal(t, [2]int{1, 1}, [2]int{p.MaxLoans, p.LoanDays})
	_, err = uc.UpdatePolicy(ctx, UpdatePolicyParams{MaxLoans: 100, LoanDays: 365})
	require.NoError(t, err)
	assert.Equal(t, []Policy{{MaxLoans: 1, LoanDays: 1}, {MaxLoans: 100, LoanDays: 365}}, repo.policies)

	for _, tt := range []struct {
		name   string
		params UpdatePolicyParams
		want   []string
	}{
		{"max loans missing", UpdatePolicyParams{LoanDays: 30}, []string{"max_loans:required"}},
		{"negative max loans", UpdatePolicyParams{MaxLoans: -1, LoanDays: 30}, []string{"max_loans:min"}},
		{"too many loans", UpdatePolicyParams{MaxLoans: 101, LoanDays: 30}, []string{"max_loans:max"}},
		{"loan days missing", UpdatePolicyParams{MaxLoans: 5}, []string{"loan_days:required"}},
		{"negative loan days", UpdatePolicyParams{MaxLoans: 5, LoanDays: -1}, []string{"loan_days:min"}},
		{"too many loan days", UpdatePolicyParams{MaxLoans: 5, LoanDays: 366}, []string{"loan_days:max"}},
		{"both missing", UpdatePolicyParams{}, []string{"max_loans:required", "loan_days:required"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.UpdatePolicy(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
		})
	}
	assert.Len(t, repo.policies, 2, "invalid policies are not saved")
}
