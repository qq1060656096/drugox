//drugox:file queue || consume

package entry

import (
	//drugox:if queue
	"bytes"
	"encoding/json"
	//drugox:end
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	//drugox:if crud
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz/biztest"
	//drugox:end
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

//drugox:if queue

// TestConsumer 检查消费者处理新建事件后写一行日志；无法解码、不合法的事件返回 Permanent，直接进死信。
func TestConsumer(t *testing.T) {
	var logs bytes.Buffer
	svc := service.NewProductService(biz.NewProductUsecase(biztest.NewRepo()))
	c := NewConsumer(slog.New(slog.NewTextHandler(&logs, nil)), func() *service.ProductService { return svc })
	message := func(value string) mqueue.TopicMessage {
		return mqueue.TopicMessage{Message: mqueue.Message{Key: "7", Value: []byte(value)}}
	}

	value, err := json.Marshal(service.ProductCreatedEvent{ID: 7, Name: "Pen"})
	require.NoError(t, err)
	require.NoError(t, c.ProductCreated(t.Context(), message(string(value))))
	assert.Contains(t, logs.String(), `msg="product created" id=7 name=Pen`)

	for name, value := range map[string]string{"undecodable": "{", "invalid": `{"id":0,"name":"Pen"}`} {
		err := c.ProductCreated(t.Context(), message(value))
		assert.True(t, mqueue.IsPermanent(err), "%s event goes to the dead letter queue: %v", name, err)
	}
}

//drugox:end
//drugox:if consume

// TestConsumerUnreadable 检查空消息、无法解码的消息返回 Permanent，直接进死信，不交给 service。
func TestConsumerUnreadable(t *testing.T) {
	c := NewConsumer(slog.New(slog.DiscardHandler), func() *service.ProductService {
		t.Fatal("an unreadable message must not reach the service")
		return nil
	})
	for name, value := range map[string]string{"empty": "", "undecodable": "{"} {
		err := c.Product(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte(value)}})
		assert.True(t, mqueue.IsPermanent(err), "%s message goes to the dead letter queue: %v", name, err)
	}
}

//drugox:end

// TestConsumeError 检查再试也不会成功的错误包成 Permanent，校验失败时错误里带各字段的提示语；其他错误原样返回，
// 由队列重试。
func TestConsumeError(t *testing.T) {
	for _, err := range []error{
		&mvalid.Error{},
		//drugox:if crud
		biz.ErrNotFound,
		bizdb.ErrUnknownTenant,
		//drugox:end
		//drugox:if consume
		service.ErrRejected,
		//drugox:end
	} {
		got := consumeError(err)
		assert.True(t, mqueue.IsPermanent(got), "%v", err)
		assert.ErrorIs(t, got, err)
	}

	ve := &mvalid.Error{Fields: []mvalid.FieldError{
		{Field: "isbn", Rule: "isbn13", Message: "ISBN x is invalid"},
		{Field: "title", Rule: "required", Message: "title is required"},
	}}
	got := consumeError(ve)
	require.True(t, mqueue.IsPermanent(got))
	assert.ErrorContains(t, got, "ISBN x is invalid; title is required")
	assert.ErrorIs(t, got, ve)

	down := errors.New("connection refused")
	assert.Equal(t, down, consumeError(down))
}
