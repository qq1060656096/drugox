package data

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/biz"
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
	return []mqueue.SendResult{{Partition: 1, Offset: 7}}, nil
}

func TestMailQueue(t *testing.T) {
	producer := &fakeProducer{}
	q := NewMailQueue(producer, "mail.send")

	r, err := q.Publish(context.Background(), biz.Mail{To: "gopher@example.com", Subject: "Hello", Body: "Hi"})
	require.NoError(t, err)
	assert.Equal(t, biz.Receipt{Partition: 1, Offset: 7}, r)
	// 消息的格式：key 是收件人，内容是 JSON，没有 header；entry 包的 Queue 按这个格式读
	assert.Equal(t, "mail.send", producer.topic)
	require.Len(t, producer.msgs, 1)
	assert.Equal(t, "gopher@example.com", producer.msgs[0].Key)
	assert.JSONEq(t, `{"to":"gopher@example.com","subject":"Hello","body":"Hi"}`, string(producer.msgs[0].Value))
	assert.Empty(t, producer.msgs[0].Headers)

	producer.err = errors.New("database is down")
	_, err = q.Publish(context.Background(), biz.Mail{To: "gopher@example.com", Subject: "Hello"})
	require.ErrorIs(t, err, producer.err)
	assert.EqualError(t, err, "publish mail: database is down")
}

func TestLogMailer(t *testing.T) {
	var logs bytes.Buffer
	m := NewLogMailer(slog.New(slog.NewTextHandler(&logs, nil)))

	require.NoError(t, m.Send(context.Background(), biz.Mail{ID: "mail.send-1-7", To: "gopher@example.com", Subject: "Hello", Body: "secret"}))
	assert.Contains(t, logs.String(), `msg="mail sent" id=mail.send-1-7 to=gopher@example.com subject=Hello`)
	assert.NotContains(t, logs.String(), "secret", "the body is not logged")
}
