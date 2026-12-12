package mail

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/data"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/entry"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/service"
)

// captureTopic 像 *mqueue.Topic 一样把内容编码成 JSON，记下最后一条消息。
type captureTopic struct{ msg mqueue.Message }

func (c *captureTopic) PublishJSON(_ context.Context, key string, v any) (mqueue.PublishResult, error) {
	b, err := json.Marshal(v)
	c.msg = mqueue.Message{Key: key, Value: b, Topic: topicSend, Partition: 2, Position: "5"}
	return mqueue.PublishResult{Partition: 2, Position: "5"}, err
}

// TestMessageFormat 检查 data 包写进队列的消息，entry 包的消费者能原样读回来：
// 消息的格式由两个包分别实现，改了一边忘了另一边时这里会失败。
func TestMessageFormat(t *testing.T) {
	topic, mailer := &captureTopic{}, &biztest.Mailer{}
	svc := service.NewMailService(biz.NewMailUsecase(data.NewMailQueue(topic), mailer))

	_, err := svc.Send(context.Background(), service.SendInput{To: "gopher@example.com", Subject: "Hello", Body: "Hi"})
	require.NoError(t, err)
	q := entry.NewQueue(func() *service.MailService { return svc })
	require.NoError(t, q.Deliver(context.Background(), topic.msg))

	assert.Equal(t, []biz.Mail{{ID: "mail_send-2-5", To: "gopher@example.com", Subject: "Hello", Body: "Hi"}}, mailer.Sent())
}
