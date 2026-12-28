package service

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/data"
)

// failAfterSave 在真正写入后返回错误，检查 service 能否回滚仓储的写入。
type failAfterSave struct {
	biz.BookRepo
	err error
}

func (r failAfterSave) Save(ctx context.Context, b *biz.Book) (*biz.Book, error) {
	if _, err := r.BookRepo.Save(ctx, b); err != nil {
		return nil, err
	}
	return nil, r.err
}

// TestRegisterRollback 检查登记失败后用原上下文查不到新书。
func TestRegisterRollback(t *testing.T) {
	db := idbtest.Open(t, data.Tenancy)
	ctx := idbtest.Context(t, db, data.Tenancy)
	repo := data.NewBookRepo()
	stop := errors.New("cancel registration")
	svc := NewBookService(biz.NewBookUsecase(failAfterSave{BookRepo: repo, err: stop}), data.Tenancy)
	_, err := svc.RegisterBook(ctx, &RegisterBookInput{ISBN: "9780132350884", Title: "Book"})
	require.ErrorIs(t, err, stop)
	_, total, err := repo.List(ctx, 1, 10)
	require.NoError(t, err)
	assert.Zero(t, total)
}

// TestConcurrentRegistration 检查两个请求同时登记同一 ISBN 时，失败的一方能拿到原书 ID。
func TestConcurrentRegistration(t *testing.T) {
	db := idbtest.Open(t, data.Tenancy)
	ctx := idbtest.Context(t, db, data.Tenancy)
	svc := NewBookService(biz.NewBookUsecase(data.NewBookRepo()), data.Tenancy)
	var wg sync.WaitGroup
	var books [2]*BookOutput
	var errs [2]error
	for i := range books {
		wg.Go(func() {
			books[i], errs[i] = svc.RegisterBook(ctx, &RegisterBookInput{ISBN: "9780132350884", Title: "Book"})
		})
	}
	wg.Wait()
	first := 0
	if errs[first] != nil {
		first = 1
	}
	require.NoError(t, errs[first])
	dup, ok := errors.AsType[*biz.DuplicateError](errs[1-first])
	require.True(t, ok, "expected duplicate, got %v", errs[1-first])
	assert.NotZero(t, books[first].ID)
	assert.Equal(t, books[first].ID, dup.ID)
}
