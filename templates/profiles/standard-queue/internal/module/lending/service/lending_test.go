package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idbtest"
	bookbiz "github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/biz"
	bookdata "github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/data"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/data"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/event"
)

// fixture 是一个测试的数据库、馆藏和借阅。
type fixture struct {
	db    *gorm.DB
	books bookbiz.BookRepo
	repo  biz.LendingRepo
	svc   *LendingService
}

func newFixture(t *testing.T, opts Options) fixture {
	_, db := idbtest.Open(t)
	repo := data.NewLendingRepo()
	svc := NewLendingService(biz.NewLendingUsecase(repo), opts)
	return fixture{db: db, books: bookdata.NewBookRepo(), repo: repo, svc: svc}
}

// book 登记一本有 copies 册的书，返回 ID。书用工厂 bookbiz.NewBook 造：新书全部可借。
func (f fixture) book(t *testing.T, ctx context.Context, isbn string, copies int) uint64 {
	t.Helper()
	nb, err := bookbiz.NewBook(ctx, bookbiz.RegisterBookParams{ISBN: isbn, Title: "Book " + isbn, Copies: copies})
	require.NoError(t, err)
	b, err := f.books.Save(ctx, nb)
	require.NoError(t, err)
	return b.ID
}

// reader 登记一位读者，返回 ID。读者用工厂 biz.NewReader 造。
func (f fixture) reader(t *testing.T, ctx context.Context) uint64 {
	t.Helper()
	nr, err := biz.NewReader(ctx, biz.CreateReaderParams{Name: "Reader"})
	require.NoError(t, err)
	r, err := f.repo.SaveReader(ctx, nr)
	require.NoError(t, err)
	return r.ID
}

// available 返回图书详情里的可借册数。
func (f fixture) available(t *testing.T, ctx context.Context, id uint64) int {
	b, err := f.books.FindByID(ctx, id)
	require.NoError(t, err)
	return b.Available
}

// TestBorrowAndReturn 检查借书、还书改动库存和读者借阅数，应还时间按借期算，图书详情里是提交后的可借册数；重复还书报错。
func TestBorrowAndReturn(t *testing.T) {
	f := newFixture(t, Options{})
	ctx := mdb.Default.WithDB(t.Context(), f.db)
	book, reader := f.book(t, ctx, "9780132350884", 2), f.reader(t, ctx)
	require.Equal(t, 2, f.available(t, ctx, book))

	loan, err := f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: book})
	require.NoError(t, err)
	assert.Equal(t, loan.BorrowedAt.AddDate(0, 0, 30), loan.DueAt, "the default policy lends for 30 days")
	assert.Equal(t, 1, f.available(t, ctx, book), "the book detail shows the copy taken")
	r, err := f.repo.FindReaderByID(ctx, reader)
	require.NoError(t, err)
	assert.Equal(t, 1, r.ActiveLoans)

	returned, err := f.svc.ReturnBook(ctx, loan.ID)
	require.NoError(t, err)
	require.NotNil(t, returned.ReturnedAt)
	loans, err := f.repo.ListLoans(ctx, reader, false)
	require.NoError(t, err)
	require.Len(t, loans, 1)
	assert.Equal(t, []time.Time{loan.BorrowedAt, loan.DueAt, *returned.ReturnedAt},
		[]time.Time{loans[0].BorrowedAt, loans[0].DueAt, *loans[0].ReturnedAt}, "times read back as returned, in UTC")
	assert.Equal(t, 2, f.available(t, ctx, book))
	_, err = f.svc.ReturnBook(ctx, loan.ID)
	require.ErrorIs(t, err, biz.ErrAlreadyReturned)
	assert.Equal(t, 2, f.available(t, ctx, book), "returning twice does not add a copy")
	_, err = f.svc.ReturnBook(ctx, 999)
	require.ErrorIs(t, err, biz.ErrLoanNotFound)

	_, err = f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: 999, BookID: book})
	require.ErrorIs(t, err, biz.ErrReaderNotFound)
	_, err = f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: 999})
	require.ErrorIs(t, err, biz.ErrBookNotFound)
	r, err = f.repo.FindReaderByID(ctx, reader)
	require.NoError(t, err)
	assert.Equal(t, 0, r.ActiveLoans, "a failed borrow rolls back the reader's count")
}

// TestLoanLimit 检查读者借到上限后不能再借，修改规则后按新规则检查。
func TestLoanLimit(t *testing.T) {
	f := newFixture(t, Options{})
	ctx := mdb.Default.WithDB(t.Context(), f.db)
	saved, err := f.repo.SavePolicy(ctx, &biz.Policy{MaxLoans: 2, LoanDays: 15})
	require.NoError(t, err)
	policy, err := f.repo.FindPolicy(ctx)
	require.NoError(t, err)
	assert.Equal(t, saved, policy, "the policy reads back as saved, times are UTC with milliseconds")
	book, reader := f.book(t, ctx, "9780132350884", 5), f.reader(t, ctx)
	for range 2 {
		_, err := f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: book})
		require.NoError(t, err)
	}
	_, err = f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: book})
	require.ErrorIs(t, err, biz.ErrLimitReached)
	assert.Equal(t, 3, f.available(t, ctx, book), "a refused borrow takes no copy")

	_, err = f.repo.SavePolicy(ctx, &biz.Policy{MaxLoans: 3, LoanDays: 15})
	require.NoError(t, err)
	loan, err := f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: book})
	require.NoError(t, err)
	assert.Equal(t, loan.BorrowedAt.AddDate(0, 0, 15), loan.DueAt)
	loans, err := f.repo.ListLoans(ctx, reader, true)
	require.NoError(t, err)
	assert.Len(t, loans, 3)
}

// TestBorrowLastCopy 检查多个读者同时借最后一册时只有一个成功，库存不会变成负数。
func TestBorrowLastCopy(t *testing.T) {
	f := newFixture(t, Options{})
	ctx := mdb.Default.WithDB(t.Context(), f.db)
	book := f.book(t, ctx, "9780132350884", 1)
	readers := []uint64{f.reader(t, ctx), f.reader(t, ctx), f.reader(t, ctx), f.reader(t, ctx)}

	var wg sync.WaitGroup
	errs := make([]error, len(readers))
	for i, r := range readers {
		wg.Go(func() { _, errs[i] = f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: r, BookID: book}) })
	}
	wg.Wait()
	var ok int
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		require.ErrorIs(t, err, biz.ErrNoCopies)
	}
	assert.Equal(t, 1, ok)
	assert.Equal(t, 0, f.available(t, ctx, book))
}

// recordingHook 记下钩子的调用，fail 不为空时 Returned 返回它。Returned 在事务里改读者姓名，用来检查回滚。
type recordingHook struct {
	fail      error
	returned  []event.Return
	committed []event.Return
}

func (h *recordingHook) Returned(ctx context.Context, ev event.Return) error {
	tx, err := mdb.Default.DB(ctx)
	if err != nil {
		return err
	}
	h.returned = append(h.returned, ev)
	if err := tx.Exec("UPDATE readers SET name = 'hooked' WHERE id = ?", ev.ReaderID).Error; err != nil {
		return err
	}
	return h.fail
}

func (h *recordingHook) Committed(_ context.Context, ev event.Return) {
	h.committed = append(h.committed, ev)
}

// TestReturnHooks 检查还书钩子在事务里拿到还回后的可借册数，提交后才调用 Committed。
func TestReturnHooks(t *testing.T) {
	h := &recordingHook{}
	f := newFixture(t, Options{Hooks: []event.Hook{h}})
	ctx := mdb.Default.WithDB(t.Context(), f.db)
	book, reader := f.book(t, ctx, "9780132350884", 1), f.reader(t, ctx)
	loan, err := f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: book})
	require.NoError(t, err)
	_, err = f.svc.ReturnBook(ctx, loan.ID)
	require.NoError(t, err)
	require.Len(t, h.returned, 1)
	assert.Equal(t, 1, h.returned[0].Available, "the book became available")
	assert.Equal(t, h.returned, h.committed)
	r, err := f.repo.FindReaderByID(ctx, reader)
	require.NoError(t, err)
	assert.Equal(t, "hooked", r.Name)
}

// TestReturnRollsBack 检查钩子失败和演练开关 FailReturn 都让整个还书回滚：借阅记录没还、库存和读者借阅数不变、钩子的改动也撤销，不调用 Committed。
func TestReturnRollsBack(t *testing.T) {
	for name, opts := range map[string]func(*recordingHook) Options{
		"hook fails": func(h *recordingHook) Options {
			h.fail = errors.New("hook failed")
			return Options{Hooks: []event.Hook{h}}
		},
		"fail_return": func(h *recordingHook) Options { return Options{Hooks: []event.Hook{h}, FailReturn: true} },
	} {
		t.Run(name, func(t *testing.T) {
			h := &recordingHook{}
			f := newFixture(t, opts(h))
			ctx := mdb.Default.WithDB(t.Context(), f.db)
			book, reader := f.book(t, ctx, "9780132350884", 1), f.reader(t, ctx)
			loan, err := f.svc.BorrowBook(ctx, &BorrowBookInput{ReaderID: reader, BookID: book})
			require.NoError(t, err)
			require.Equal(t, 0, f.available(t, ctx, book))

			_, err = f.svc.ReturnBook(ctx, loan.ID)
			require.Error(t, err)
			assert.Equal(t, 0, f.available(t, ctx, book))
			r, err := f.repo.FindReaderByID(ctx, reader)
			require.NoError(t, err)
			assert.Equal(t, [2]any{1, "Reader"}, [2]any{r.ActiveLoans, r.Name})
			loans, err := f.repo.ListLoans(ctx, reader, true)
			require.NoError(t, err)
			assert.Len(t, loans, 1, "the loan is still open")
			assert.Empty(t, h.committed)
		})
	}
}
