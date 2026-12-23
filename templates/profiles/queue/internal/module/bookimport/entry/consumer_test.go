package entry

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/bookimport/service"
)

// TestConsumerUndecodable 检查无法解码的消息直接进死信，不调用 service。
func TestConsumerUndecodable(t *testing.T) {
	c := NewConsumer(func() *service.BookImportService { panic("service must not be called") })
	err := c.BookImport(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte(`"not an object"`)}})
	require.True(t, mqueue.IsPermanent(err), "%v", err)
	assert.ErrorContains(t, err, "decode message")
}

// TestConsumeError 检查图书不合法、租户有问题时直接进死信，不合法时错误里带各字段的提示语；其他错误原样返回，
// 由队列重试。
func TestConsumeError(t *testing.T) {
	for _, err := range []error{&mvalid.Error{}, idb.ErrUnknownTenant} {
		wrapped := fmt.Errorf("bookimport: import book %q: %w", "x", err)
		assert.True(t, mqueue.IsPermanent(consumeError(wrapped)), "%v", err)
	}

	ve := &mvalid.Error{Fields: []mvalid.FieldError{
		{Field: "isbn", Rule: "isbn13", Message: "ISBN x is invalid"},
		{Field: "title", Rule: "required", Message: "title is required"},
	}}
	got := consumeError(fmt.Errorf("bookimport: import book %q: %w", "x", ve))
	require.True(t, mqueue.IsPermanent(got))
	assert.ErrorContains(t, got, "ISBN x is invalid; title is required")
	assert.ErrorIs(t, got, ve)

	down := errors.New("database down")
	assert.Equal(t, down, consumeError(down))
}
