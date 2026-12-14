package mail

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/data"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/entry"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/service"
)

// captureProducer 像 *mqueue.Producer 一样发送，记下最后一条消息，按处理函数收到的样子返回。
type captureProducer struct{ msg mqueue.TopicMessage }

func (c *captureProducer) Send(_ context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	c.msg = mqueue.TopicMessage{Message: msgs[len(msgs)-1], Topic: topic, Partition: 2, Offset: 5, Attempt: 1}
	return []mqueue.SendResult{{Partition: 2, Offset: 5}}, nil
}

// TestMessageFormat 检查 data 包写进队列的消息，entry 包的处理函数能原样读回来：
// 消息的格式由两个包分别实现，改了一边忘了另一边时这里会失败。
func TestMessageFormat(t *testing.T) {
	producer, mailer := &captureProducer{}, &biztest.Mailer{}
	svc := service.NewMailService(biz.NewMailUsecase(data.NewMailQueue(producer, topicSend), mailer))

	_, err := svc.Send(context.Background(), service.SendInput{To: "gopher@example.com", Subject: "Hello", Body: "Hi"})
	require.NoError(t, err)
	q := entry.NewQueue(func() *service.MailService { return svc })
	require.NoError(t, q.Deliver(context.Background(), producer.msg))

	assert.Equal(t, []biz.Mail{{ID: "mail.send-2-5", To: "gopher@example.com", Subject: "Hello", Body: "Hi"}}, mailer.Sent())
}
