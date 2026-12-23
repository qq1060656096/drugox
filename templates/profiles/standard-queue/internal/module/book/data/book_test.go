package data

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/stock"
)

// TestRegisterIsUnique 检查同一个 ISBN 只能登记一次，重复登记和重复导入都不覆盖原书。
func TestRegisterIsUnique(t *testing.T) {
	_, db := idbtest.Open(t, Tenancy)
	repo := NewBookRepo(NewData(db, idbtest.Cache(t, Tenancy)))
	ctx := idbtest.Context(t, Tenancy)

	first, err := repo.Save(ctx, &biz.Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 2})
	require.NoError(t, err)
	assert.Equal(t, 2, first.Available)

	_, err = repo.Save(ctx, &biz.Book{ISBN: "9780132350884", Title: "Another Title", Copies: 1})
	dup, ok := err.(*biz.DuplicateError)
	require.True(t, ok, "want *biz.DuplicateError, got %v", err)
	assert.Equal(t, first.ID, dup.ID)

	created, err := repo.SaveIfAbsent(ctx, &biz.Book{ISBN: "9780132350884", Title: "Imported", Copies: 1})
	require.NoError(t, err)
	assert.False(t, created)
	got, err := repo.FindByID(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "Clean Code", got.Title, "the first registration is kept")

	created, err = repo.SaveIfAbsent(ctx, &biz.Book{ISBN: "9780134190440", Title: "Imported", Copies: 1})
	require.NoError(t, err)
	assert.True(t, created)
	_, total, err := repo.List(ctx, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
}

// TestCopiesOnLoan 检查有册数借出时不能删除，册数不能改得比借出的少，可借册数随册数增减；
// 借出、还回后删除缓存，详情和提交结果一致。
func TestCopiesOnLoan(t *testing.T) {
	_, db := idbtest.Open(t, Tenancy)
	cache := idbtest.Cache(t, Tenancy)
	repo := NewBookRepo(NewData(db, cache))
	ctx := idbtest.Context(t, Tenancy)

	b, err := repo.Save(ctx, &biz.Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 2})
	require.NoError(t, err)
	_, err = repo.FindByID(ctx, b.ID) // 预热缓存
	require.NoError(t, err)

	require.NoError(t, db.Transaction(ctx, func(tx *gorm.DB) error { return stock.Take(tx, b.ID) }))
	require.NoError(t, stock.Forget(ctx, cache, b.ID))
	got, err := repo.FindByID(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Available, "the cache is refreshed after the commit")

	require.ErrorIs(t, repo.Delete(ctx, b.ID), biz.ErrOnLoan)
	titleOnly, err := repo.Update(ctx, &biz.Book{ID: b.ID, Title: "Clean Code, 2nd"})
	require.NoError(t, err, "copies 0 keeps the copies")
	assert.Equal(t, [2]int{2, 1}, [2]int{titleOnly.Copies, titleOnly.Available})
	shrink, err := repo.Update(ctx, &biz.Book{ID: b.ID, Title: "Clean Code", Copies: 1})
	require.NoError(t, err, "one copy is in and one is out")
	assert.Equal(t, 0, shrink.Available)
	grow, err := repo.Update(ctx, &biz.Book{ID: b.ID, Title: "Clean Code", Copies: 3})
	require.NoError(t, err)
	assert.Equal(t, 2, grow.Available)
	for range 2 {
		require.NoError(t, db.Transaction(ctx, func(tx *gorm.DB) error { return stock.Take(tx, b.ID) }))
	}
	_, err = repo.Update(ctx, &biz.Book{ID: b.ID, Title: "x", Copies: 2})
	require.ErrorIs(t, err, biz.ErrOnLoan, "three copies are out")
	for range 2 {
		require.NoError(t, db.Transaction(ctx, func(tx *gorm.DB) error { _, err := stock.Restore(tx, b.ID); return err }))
	}

	var available int
	require.NoError(t, db.Transaction(ctx, func(tx *gorm.DB) (err error) { available, err = stock.Restore(tx, b.ID); return err }))
	assert.Equal(t, 3, available)
	require.NoError(t, repo.Delete(ctx, b.ID))
	_, err = repo.FindByID(ctx, b.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestTakeLastCopy 检查两个事务同时借最后一册时只有一个成功，没有可借的返回 stock.ErrUnavailable。
func TestTakeLastCopy(t *testing.T) {
	_, db := idbtest.Open(t, Tenancy)
	repo := NewBookRepo(NewData(db, idbtest.Cache(t, Tenancy)))
	ctx := idbtest.Context(t, Tenancy)
	b, err := repo.Save(ctx, &biz.Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 1})
	require.NoError(t, err)

	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- db.Transaction(ctx, func(tx *gorm.DB) error { return stock.Take(tx, b.ID) }) }()
	}
	var ok, unavailable int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.Is(err, stock.ErrUnavailable):
			unavailable++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, [2]int{1, 1}, [2]int{ok, unavailable})
	require.ErrorIs(t, db.Transaction(ctx, func(tx *gorm.DB) error { return stock.Take(tx, 999) }), stock.ErrNotFound)
}

// TestTenantsKeepTheirBooks 在多库多租户时检查两个租户 ID 相同、书名不同的图书各自返回，缓存预热后也一样；
// 没带租户时返回 ErrUnknownTenant。
func TestTenantsKeepTheirBooks(t *testing.T) {
	if Tenancy != idb.TenantDBs {
		t.Skip("the module has no tenant databases")
	}
	_, db := idbtest.Open(t, Tenancy)
	repo := NewBookRepo(NewData(db, idbtest.Cache(t, Tenancy)))
	a, b := idbtest.WithTenant(t.Context(), "a"), idbtest.WithTenant(t.Context(), "b")
	ba, err := repo.Save(a, &biz.Book{ISBN: "9780132350884", Title: "Book of A", Copies: 1})
	require.NoError(t, err)
	bb, err := repo.Save(b, &biz.Book{ISBN: "9780132350884", Title: "Book of B", Copies: 1})
	require.NoError(t, err, "the same ISBN in another tenant is another book")
	require.Equal(t, ba.ID, bb.ID)
	for range 3 {
		got, err := repo.FindByID(a, ba.ID)
		require.NoError(t, err)
		assert.Equal(t, "Book of A", got.Title)
		got, err = repo.FindByID(b, bb.ID)
		require.NoError(t, err)
		assert.Equal(t, "Book of B", got.Title)
	}
	_, err = repo.FindByID(t.Context(), ba.ID)
	assert.ErrorIs(t, err, idb.ErrUnknownTenant, "without a tenant the cache of the tenant bin fails first")
}
