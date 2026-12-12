package data

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/biz"
)

// fakeTopic 记下发送的 key 和编码后的内容，返回固定的位置或错误，代替 *mqueue.Topic。
type fakeTopic struct {
	msgs []mqueue.Message
	err  error
}

func (f *fakeTopic) PublishJSON(_ context.Context, key string, v any) (mqueue.PublishResult, error) {
	if f.err != nil {
		return mqueue.PublishResult{}, f.err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return mqueue.PublishResult{}, err
	}
	f.msgs = append(f.msgs, mqueue.Message{Key: key, Value: b})
	return mqueue.PublishResult{Partition: 1, Position: "7"}, nil
}

func TestMailQueue(t *testing.T) {
	topic := &fakeTopic{}
	q := NewMailQueue(topic)

	r, err := q.Publish(context.Background(), biz.Mail{To: "gopher@example.com", Subject: "Hello", Body: "Hi"})
	require.NoError(t, err)
	assert.Equal(t, biz.Receipt{Partition: 1, Position: "7"}, r)
	// 消息的格式：key 是收件人，内容是 JSON；entry 包的 Queue 按这个格式读
	require.Len(t, topic.msgs, 1)
	assert.Equal(t, "gopher@example.com", topic.msgs[0].Key)
	assert.JSONEq(t, `{"to":"gopher@example.com","subject":"Hello","body":"Hi"}`, string(topic.msgs[0].Value))

	topic.err = errors.New("database is down")
	_, err = q.Publish(context.Background(), biz.Mail{To: "gopher@example.com", Subject: "Hello"})
	require.ErrorIs(t, err, topic.err)
	assert.EqualError(t, err, "publish mail: database is down")
}

func TestLogMailer(t *testing.T) {
	var logs bytes.Buffer
	m := NewLogMailer(slog.New(slog.NewTextHandler(&logs, nil)))

	require.NoError(t, m.Send(context.Background(), biz.Mail{ID: "mail_send-1-7", To: "gopher@example.com", Subject: "Hello", Body: "secret"}))
	assert.Contains(t, logs.String(), `msg="mail sent" id=mail_send-1-7 to=gopher@example.com subject=Hello`)
	assert.NotContains(t, logs.String(), "secret", "the body is not logged")
}
