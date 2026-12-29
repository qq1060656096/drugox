package data

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/book/biz"
)

// newBook 用工厂 biz.NewBook 造一本要保存的新书：新书全部可借。
func newBook(t *testing.T, isbn, title string, copies int) *biz.Book {
	t.Helper()
	b, err := biz.NewBook(t.Context(), biz.RegisterBookParams{ISBN: isbn, Title: title, Copies: copies})
	require.NoError(t, err)
	return b
}

// TestRegisterIsUnique 检查同一个 ISBN 只能登记一次，重复登记和重复导入都不覆盖原书。
func TestRegisterIsUnique(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewBookRepo()
	ctx := mdb.Default.WithDB(t.Context(), db)

	first, err := repo.Save(ctx, newBook(t, "9780132350884", "Clean Code", 2))
	require.NoError(t, err)
	assert.Equal(t, 2, first.Available)

	_, err = repo.Save(ctx, newBook(t, "9780132350884", "Another Title", 1))
	dup, ok := err.(*biz.DuplicateError)
	require.True(t, ok, "want *biz.DuplicateError, got %v", err)
	assert.Equal(t, first.ID, dup.ID)

	created, err := repo.SaveIfAbsent(ctx, newBook(t, "9780132350884", "Imported", 1))
	require.NoError(t, err)
	assert.False(t, created)
	got, err := repo.FindByID(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, first, got, "the first registration is kept and reads back as saved, times are UTC with milliseconds")

	created, err = repo.SaveIfAbsent(ctx, newBook(t, "9780134190440", "Imported", 1))
	require.NoError(t, err)
	assert.True(t, created)
	_, total, err := repo.List(ctx, 1, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
}

// lend 直接把图书 id 的可借册数加上 delta：负数当作借出，正数当作还回。本项目没有借阅模块，测试用它模拟。
func lend(t *testing.T, db *gorm.DB, id uint64, delta int) {
	t.Helper()
	err := db.WithContext(t.Context()).Model(&record{}).Where("id = ?", id).Update("available", gorm.Expr("available + ?", delta)).Error
	require.NoError(t, err)
}

// TestCopiesOnLoan 检查有册数借出时不能删除，册数不能改得比借出的少，可借册数随册数增减。
func TestCopiesOnLoan(t *testing.T) {
	_, db := idbtest.Open(t)
	repo := NewBookRepo()
	ctx := mdb.Default.WithDB(t.Context(), db)

	b, err := repo.Save(ctx, newBook(t, "9780132350884", "Clean Code", 2))
	require.NoError(t, err)

	lend(t, db, b.ID, -1)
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
	lend(t, db, b.ID, -2)
	_, err = repo.Update(ctx, &biz.Book{ID: b.ID, Title: "x", Copies: 2})
	require.ErrorIs(t, err, biz.ErrOnLoan, "three copies are out")

	lend(t, db, b.ID, 3)
	require.NoError(t, repo.Delete(ctx, b.ID))
	_, err = repo.FindByID(ctx, b.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
}
