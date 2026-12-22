package entry

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/loanpoints/service"
)

// TestConsumerUndecodable 检查空的、无法解码的消息直接进死信，不调用 service。
func TestConsumerUndecodable(t *testing.T) {
	c := NewConsumer(func() *service.PointService { panic("service must not be called") })
	for value, want := range map[string]string{"": "empty message", "not json": "decode message", `"text"`: "decode message"} {
		err := c.LoanReturned(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte(value)}})
		require.True(t, mqueue.IsPermanent(err), "%q: %v", value, err)
		assert.ErrorContains(t, err, want)
	}
}

// TestConsumeError 检查再试也不会成功的错误直接进死信，缺字段时错误里带各字段的提示语；其他错误原样返回，由队列重试。
func TestConsumeError(t *testing.T) {
	assert.True(t, mqueue.IsPermanent(consumeError(fmt.Errorf("%w: status 422", service.ErrRejected))))

	ve := &mvalid.Error{Fields: []mvalid.FieldError{{Field: "loan_id", Rule: "required", Message: "loan_id is required"}}}
	got := consumeError(ve)
	require.True(t, mqueue.IsPermanent(got))
	assert.ErrorContains(t, got, "loan_id is required")

	down := errors.New("connection refused")
	assert.Equal(t, down, consumeError(down))
}
