package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/biz/biztest"
)

// fakeProducer 记下发送的 topic 和消息，err 不为空时发送失败。
type fakeProducer struct {
	topics []string
	sent   []mqueue.Message
	err    error
}

func (p *fakeProducer) Send(_ context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	if p.err != nil {
		return nil, p.err
	}
	for range msgs {
		p.topics = append(p.topics, topic)
	}
	p.sent = append(p.sent, msgs...)
	return make([]mqueue.SendResult, len(msgs)), nil
}

// TestCreatePublishesEvent 检查新建后发一条新建事件：key 是记录 ID，value 是新记录；消费者能解码它。
func TestCreatePublishesEvent(t *testing.T) {
	p := &fakeProducer{}
	svc := NewTicketService(biz.NewTicketUsecase(biztest.NewRepo()), WithEvents(p, "ticket.created"))
	out, err := svc.Create(t.Context(), Input{Name: "Pen"})
	require.NoError(t, err)

	require.Len(t, p.sent, 1)
	assert.Equal(t, []string{"ticket.created"}, p.topics)
	assert.Equal(t, "1", p.sent[0].Key)
	var got Output
	require.NoError(t, json.Unmarshal(p.sent[0].Value, &got))
	assert.Equal(t, out, got)

	handled, err := svc.HandleCreated(t.Context(), mqueue.TopicMessage{Message: p.sent[0]})
	require.NoError(t, err)
	assert.Equal(t, out, handled)

	_, err = svc.Create(t.Context(), Input{})
	require.Error(t, err)
	assert.Len(t, p.sent, 1, "an invalid input sends nothing")
}

// TestCreateSendFails 检查发送失败时 Create 返回错误，但记录已经保存。
func TestCreateSendFails(t *testing.T) {
	repo := biztest.NewRepo()
	svc := NewTicketService(biz.NewTicketUsecase(repo), WithEvents(&fakeProducer{err: errors.New("queue down")}, "ticket.created"))
	_, err := svc.Create(t.Context(), Input{Name: "Pen"})
	require.ErrorContains(t, err, "queue down")

	saved, err := svc.Get(t.Context(), 1)
	require.NoError(t, err, "the record is saved before the event is sent")
	assert.Equal(t, "Pen", saved.Name)
}

// TestHandleCreatedInvalid 检查无法解码的消息返回 Permanent：不再重试，直接进死信。
func TestHandleCreatedInvalid(t *testing.T) {
	svc := NewTicketService(biz.NewTicketUsecase(biztest.NewRepo()))
	_, err := svc.HandleCreated(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte("{")}})
	require.True(t, mqueue.IsPermanent(err), "an undecodable event goes to the dead letter queue: %v", err)
	assert.Contains(t, err.Error(), "decode created event")
}
