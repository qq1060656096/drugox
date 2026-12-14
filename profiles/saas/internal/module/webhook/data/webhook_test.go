package data

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
)

// fakeProducer 记下发送到的 topic 和消息，返回固定的位置或错误，代替 *mqueue.Producer。
type fakeProducer struct {
	topic string
	msgs  []mqueue.Message
	err   error
}

func (f *fakeProducer) Send(_ context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.topic = topic
	f.msgs = append(f.msgs, msgs...)
	return []mqueue.SendResult{{Partition: 2, Offset: 41}}, nil
}

func TestEventQueue(t *testing.T) {
	producer := &fakeProducer{}
	q := NewEventQueue(producer, "webhook.received")

	r, err := q.Publish(context.Background(), biz.Event{Source: "github", Body: []byte(`{"a":1}`)})
	require.NoError(t, err)
	assert.Equal(t, biz.Receipt{Partition: 2, Offset: 41}, r)
	// 消息的格式：key 是来源，内容是原样的请求体，没有 header；entry 包的 Queue 按这个格式读
	assert.Equal(t, "webhook.received", producer.topic)
	assert.Equal(t, []mqueue.Message{{Key: "github", Value: []byte(`{"a":1}`)}}, producer.msgs)

	producer.err = errors.New("broker unavailable")
	_, err = q.Publish(context.Background(), biz.Event{Source: "github", Body: []byte("{}")})
	require.ErrorIs(t, err, producer.err)
	assert.EqualError(t, err, "publish webhook from github: broker unavailable")
}
