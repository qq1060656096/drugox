package entry

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/service"
)

// TestConsumerUndecodable 检查无法解码的消息直接进死信，不调用 service。
func TestConsumerUndecodable(t *testing.T) {
	c := NewConsumer(func() *service.NoticeService { panic("service must not be called") })
	err := c.BookAvailable(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte("{")}})
	require.True(t, mqueue.IsPermanent(err), "%v", err)
	assert.ErrorContains(t, err, "decode message")
}

// TestConsumeError 检查再试也不会成功的错误直接进死信，校验失败时错误里带各字段的提示语；其他错误原样返回，
// 由队列重试。
func TestConsumeError(t *testing.T) {
	for _, err := range []error{&mvalid.Error{}, biz.ErrReaderNotFound, biz.ErrBookNotFound, idb.ErrUnknownTenant} {
		assert.True(t, mqueue.IsPermanent(consumeError(err)), "%v", err)
	}

	ve := &mvalid.Error{Fields: []mvalid.FieldError{
		{Field: "isbn", Rule: "isbn13", Message: "ISBN x is invalid"},
		{Field: "title", Rule: "required", Message: "title is required"},
	}}
	got := consumeError(ve)
	require.True(t, mqueue.IsPermanent(got))
	assert.ErrorContains(t, got, "ISBN x is invalid; title is required")
	assert.ErrorIs(t, got, ve)

	failed := errors.New("reader 1 not notified")
	assert.Equal(t, failed, consumeError(failed))
}
