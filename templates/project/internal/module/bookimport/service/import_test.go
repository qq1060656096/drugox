package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb/bizdbtest"
	bookservice "github.com/qq1060656096/drugox/templates/project/internal/module/book/service"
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

// TestImportScenario 按示例 queue 的复核数据：同一 ISBN 的两种写法和一个无效 ISBN。
// 提交时三条都发出去，不入库；处理后入库 1 本、书名不被第二条改写，无效的那条返回 Permanent（进死信）。
func TestImportScenario(t *testing.T) {
	_, db := bizdbtest.Open(t)
	books := bookservice.New(db, bizdbtest.Cache(t))
	p := &fakeProducer{}
	s := New(books, p, "book.import")
	ctx := bizdbtest.Context(t)

	out, err := s.Submit(ctx, []Item{
		{ISBN: "978-0-13-235088-4", Title: "Clean Code"},
		{ISBN: "9780132350884", Title: "Clean Code, another title"},
		{ISBN: "invalid", Title: "Bad"},
	})
	require.NoError(t, err)
	assert.Equal(t, 3, out.Accepted)
	require.Len(t, p.sent, 3)
	assert.Equal(t, p.sent[0].Key, p.sent[1].Key, "both spellings use the same key")
	list, err := books.List(ctx, bookservice.ListQuery{})
	require.NoError(t, err)
	assert.Zero(t, list.Total, "submitting does not store books")

	var errs []error
	for i, m := range p.sent {
		for range 2 { // 每条投递两次：重复投递不能多登记
			errs = append(errs, s.Handle(ctx, mqueue.TopicMessage{Message: m, Offset: int64(i), Attempt: 1}))
		}
	}
	for _, err := range errs[:4] {
		require.NoError(t, err)
	}
	for _, err := range errs[4:] {
		require.True(t, mqueue.IsPermanent(err), "invalid ISBN goes to the dead letter queue: %v", err)
		assert.Contains(t, err.Error(), "invalid", "the error explains why")
	}
	list, err = books.List(ctx, bookservice.ListQuery{})
	require.NoError(t, err)
	require.EqualValues(t, 1, list.Total)
	assert.Equal(t, "Clean Code", list.Items[0].Title)
	assert.Equal(t, "9780132350884", list.Items[0].ISBN)
}

// TestImportFailures 检查批次大小的校验、发送失败，以及无法解码的消息直接进死信。
func TestImportFailures(t *testing.T) {
	_, db := bizdbtest.Open(t)
	p := &fakeProducer{err: errors.New("queue down")}
	s := New(bookservice.New(db, bizdbtest.Cache(t)), p, "book.import")
	ctx := bizdbtest.Context(t)

	_, err := s.Submit(ctx, nil)
	require.Error(t, err)
	_, err = s.Submit(ctx, []Item{{ISBN: "9780132350884", Title: "x"}})
	require.ErrorIs(t, err, p.err)

	bad, _ := json.Marshal("not an object")
	err = s.Handle(ctx, mqueue.TopicMessage{Message: mqueue.Message{Value: bad}})
	assert.True(t, mqueue.IsPermanent(err))
}
