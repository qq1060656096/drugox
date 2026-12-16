package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb/bizdbtest"
	bookbiz "github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
	bookdata "github.com/qq1060656096/drugox/templates/project/internal/module/book/data"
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
func newBooks(t *testing.T, db *bizdb.DB) *bookbiz.BookUsecase {
	return bookbiz.NewBookUsecase(bookdata.NewBookRepo(bookdata.NewData(db, bizdbtest.Cache(t, bookdata.Tenancy))))
}

// TestImportScenario 用同一 ISBN 的两种写法和一个无效 ISBN 验证批量导入。
// 提交时三条都发出去，不入库；处理后入库 1 本、书名不被第二条改写，无效的那条返回 Permanent（进死信）。
func TestImportScenario(t *testing.T) {
	_, db := bizdbtest.Open(t, bookdata.Tenancy)
	books := newBooks(t, db)
	p := &fakeProducer{}
	s := NewBookImportService(books, p, "book.import")
	ctx := bizdbtest.Context(t, bookdata.Tenancy)

	reply, err := s.ImportBooks(ctx, &ImportBooksRequest{Books: []Item{
		{ISBN: "978-0-13-235088-4", Title: "Clean Code"},
		{ISBN: "9780132350884", Title: "Clean Code, another title"},
		{ISBN: "invalid", Title: "Bad"},
	}})
	require.NoError(t, err)
	assert.Equal(t, 3, reply.Accepted)
	require.Len(t, p.sent, 3)
	assert.Equal(t, p.sent[0].Key, p.sent[1].Key, "both spellings use the same key")
	_, total, err := books.ListBook(ctx, 1, 20)
	require.NoError(t, err)
	assert.Zero(t, total, "submitting does not store books")

	var errs []error
	for i, m := range p.sent {
		for range 2 { // 每条投递两次：重复投递不能多登记
			errs = append(errs, s.HandleBookImport(ctx, mqueue.TopicMessage{Message: m, Offset: int64(i), Attempt: 1}))
		}
	}
	for _, err := range errs[:4] {
		require.NoError(t, err)
	}
	for _, err := range errs[4:] {
		require.True(t, mqueue.IsPermanent(err), "invalid ISBN goes to the dead letter queue: %v", err)
		assert.Contains(t, err.Error(), "invalid", "the error explains why")
	}
	items, total, err := books.ListBook(ctx, 1, 20)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, "Clean Code", items[0].Title)
	assert.Equal(t, "9780132350884", items[0].ISBN)
}

// TestImportFailures 检查批次大小的校验、发送失败，以及无法解码的消息直接进死信。
func TestImportFailures(t *testing.T) {
	_, db := bizdbtest.Open(t, bookdata.Tenancy)
	p := &fakeProducer{err: errors.New("queue down")}
	s := NewBookImportService(newBooks(t, db), p, "book.import")
	ctx := bizdbtest.Context(t, bookdata.Tenancy)

	_, err := s.ImportBooks(ctx, &ImportBooksRequest{})
	require.Error(t, err)
	_, err = s.ImportBooks(ctx, &ImportBooksRequest{Books: []Item{{ISBN: "9780132350884", Title: "x"}}})
	require.ErrorIs(t, err, p.err)

	bad, _ := json.Marshal("not an object")
	err = s.HandleBookImport(ctx, mqueue.TopicMessage{Message: mqueue.Message{Value: bad}})
	assert.True(t, mqueue.IsPermanent(err))
}
