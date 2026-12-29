//drugox:file queue || consume

package service

import (
	//drugox:if queue
	"context"
	"encoding/json"
	//drugox:end
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	//drugox:if queue
	"github.com/qq1060656096/drugox/mqueue"
	//drugox:end
	"github.com/qq1060656096/drugox/mvalid"
	//drugox:if crud

	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz/biztest"
	//drugox:end
)

//drugox:if queue

// fakeProducer 记下发送的 topic 和消息，err 不为空、ctx 已经结束时发送失败。
type fakeProducer struct {
	topics []string
	sent   []mqueue.Message
	err    error
}

func (p *fakeProducer) Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	if p.err != nil {
		return nil, p.err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for range msgs {
		p.topics = append(p.topics, topic)
	}
	p.sent = append(p.sent, msgs...)
	return make([]mqueue.SendResult, len(msgs)), nil
}

// TestCreatePublishesEvent 检查新建后发一条新建事件：key 是记录 ID，value 是 ProductCreatedEvent 的 JSON。
func TestCreatePublishesEvent(t *testing.T) {
	p := &fakeProducer{}
	svc := NewProductService(biz.NewProductUsecase(biztest.NewRepo()), WithEvents(p, "product.created"))
	out, err := svc.CreateProduct(t.Context(), &CreateProductInput{Name: "Pen"})
	require.NoError(t, err)

	require.Len(t, p.sent, 1)
	assert.Equal(t, []string{"product.created"}, p.topics)
	assert.Equal(t, "1", p.sent[0].Key)
	var got ProductCreatedEvent
	require.NoError(t, json.Unmarshal(p.sent[0].Value, &got))
	assert.Equal(t, ProductCreatedEvent{ID: out.ID, Name: "Pen", Status: out.Status}, got)
	require.NoError(t, svc.HandleProductCreated(t.Context(), &got), "the sent event is valid")

	_, err = svc.CreateProduct(t.Context(), &CreateProductInput{})
	require.Error(t, err)
	assert.Len(t, p.sent, 1, "an invalid input sends nothing")
}

// TestCreateSendFails 检查发送失败时 CreateProduct 返回错误，但记录已经保存。
func TestCreateSendFails(t *testing.T) {
	repo := biztest.NewRepo()
	svc := NewProductService(biz.NewProductUsecase(repo), WithEvents(&fakeProducer{err: errors.New("queue down")}, "product.created"))
	_, err := svc.CreateProduct(t.Context(), &CreateProductInput{Name: "Pen"})
	require.ErrorContains(t, err, "queue down")

	saved, err := svc.GetProduct(t.Context(), 1)
	require.NoError(t, err, "the record is saved before the event is sent")
	assert.Equal(t, "Pen", saved.Name)
}

// TestCreateClientDisconnects 检查客户端在记录保存后断开（请求的 ctx 取消）时，新建事件照常发出。
func TestCreateClientDisconnects(t *testing.T) {
	p := &fakeProducer{}
	svc := NewProductService(biz.NewProductUsecase(biztest.NewRepo()), WithEvents(p, "product.created"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // 测试用的仓储不看 ctx，记录照样保存
	_, err := svc.CreateProduct(ctx, &CreateProductInput{Name: "Pen"})
	require.NoError(t, err)
	assert.Len(t, p.sent, 1)
}

// TestHandleProductCreatedInvalid 检查不合法的事件返回 *mvalid.Error，由 entry 转成直接进死信。
func TestHandleProductCreatedInvalid(t *testing.T) {
	svc := NewProductService(biz.NewProductUsecase(biztest.NewRepo()))
	err := svc.HandleProductCreated(t.Context(), &ProductCreatedEvent{Name: "Pen"})
	ve, ok := errors.AsType[*mvalid.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, "id", ve.Fields[0].Field)
}

//drugox:end
//drugox:if consume

// TestHandleProduct 检查合法的消息处理成功，缺字段的返回 *mvalid.Error，由 entry 转成直接进死信。
func TestHandleProduct(t *testing.T) {
	//drugox:if crud
	svc := NewProductService(biz.NewProductUsecase(biztest.NewRepo()))
	//drugox:else
	// svc := NewProductService()
	//drugox:end
	//drugox:if uintid
	// require.NoError(t, svc.HandleProduct(t.Context(), &ProductEvent{ID: 7}))
	//drugox:else
	require.NoError(t, svc.HandleProduct(t.Context(), &ProductEvent{ID: "7"}))
	//drugox:end

	err := svc.HandleProduct(t.Context(), &ProductEvent{})
	ve, ok := errors.AsType[*mvalid.Error](err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, "id", ve.Fields[0].Field)
}

//drugox:end
