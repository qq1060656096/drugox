package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/infra/idbtest"
	bookbiz "github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/book/biz"
	bookdata "github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/book/data"
)

// fakeProducer 记下发送的消息，err 不为空时发送失败。
type fakeProducer struct {
	sent []mqueue.Message
	err  error
}

func (p *fakeProducer) Send(_ context.Context, _ string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.sent = append(p.sent, msgs...)
	return make([]mqueue.SendResult, len(msgs)), nil
}

// newBooks 在 db 上组装 book 模块的 BookUsecase，和 book.NewUsecase 一样。
func newBooks(db *gorm.DB) *bookbiz.BookUsecase {
	return bookbiz.NewBookUsecase(bookdata.NewBookRepo())
}

// TestImportScenario 用同一 ISBN 的两种写法和一个无效 ISBN 验证批量导入。
// 提交时三条都发出去，不入库；处理后入库 1 本、书名不被第二条改写，无效的那条返回 Permanent（进死信）。
func TestImportScenario(t *testing.T) {
	_, db := idbtest.Open(t)
	books := newBooks(db)
	p := &fakeProducer{}
	s := NewBookImportService(books, p, "book.import")
	ctx := mdb.Default.WithDB(t.Context(), db)

	out, err := s.ImportBooks(ctx, &ImportBooksInput{Books: []Item{
		{ISBN: "978-0-13-235088-4", Title: "Clean Code"},
		{ISBN: "9780132350884", Title: "Clean Code, another title"},
		{ISBN: "invalid", Title: "Bad"},
	}})
	require.NoError(t, err)
	assert.Equal(t, 3, out.Accepted)
	require.Len(t, p.sent, 3)
	assert.Equal(t, p.sent[0].Key, p.sent[1].Key, "both spellings use the same key")
	page, err := books.ListBook(ctx, bookbiz.ListBookParams{Page: 1, Size: 20})
	require.NoError(t, err)
	assert.Zero(t, page.Total, "submitting does not store books")

	var errs []error
	for _, m := range p.sent {
		var it Item
		require.NoError(t, json.Unmarshal(m.Value, &it))
		for range 2 { // 每条投递两次：重复投递不能多登记
			errs = append(errs, s.HandleBookImport(ctx, &it))
		}
	}
	for _, err := range errs[:4] {
		require.NoError(t, err)
	}
	for _, err := range errs[4:] {
		ve, ok := errors.AsType[*mvalid.Error](err)
		require.True(t, ok, "an invalid ISBN fails validation: %v", err)
		assert.Equal(t, "isbn", ve.Fields[0].Field)
	}
	page, err = books.ListBook(ctx, bookbiz.ListBookParams{Page: 1, Size: 20})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.Total)
	assert.Equal(t, "Clean Code", page.Items[0].Title)
	assert.Equal(t, "9780132350884", page.Items[0].ISBN)
	assert.Equal(t, [2]int{1, 1}, [2]int{page.Items[0].Copies, page.Items[0].Available}, "an imported book is available")
}

// TestImportFailures 检查批次大小的校验和发送失败。
func TestImportFailures(t *testing.T) {
	_, db := idbtest.Open(t)
	p := &fakeProducer{err: errors.New("queue down")}
	s := NewBookImportService(newBooks(db), p, "book.import")
	ctx := mdb.Default.WithDB(t.Context(), db)

	_, err := s.ImportBooks(ctx, &ImportBooksInput{})
	require.Error(t, err)
	_, err = s.ImportBooks(ctx, &ImportBooksInput{Books: []Item{{ISBN: "9780132350884", Title: "x"}}})
	require.ErrorIs(t, err, p.err)
}
