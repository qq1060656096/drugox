package entry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/service"
)

func TestQueueDeliver(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		mailerFail bool
		want       []biz.Mail // 发送出去的邮件
		permanent  bool       // 返回 mqueue.Permanent：不再重试，直接进死信
		retry      bool       // 返回普通错误：按配置原地重试
	}{
		{name: "sent", value: `{"to":"gopher@example.com","subject":"Hello","body":"Hi"}`,
			want: []biz.Mail{{ID: "mail.send-1-7", To: "gopher@example.com", Subject: "Hello", Body: "Hi"}}},
		{name: "unknown fields are ignored", value: `{"to":"gopher@example.com","subject":"Hello","priority":1}`,
			want: []biz.Mail{{ID: "mail.send-1-7", To: "gopher@example.com", Subject: "Hello"}}},
		{name: "not json", value: "to=gopher", permanent: true},
		{name: "invalid address", value: `{"to":"gopher","subject":"Hello"}`, permanent: true},
		{name: "mailer fails", value: `{"to":"gopher@example.com","subject":"Hello"}`, mailerFail: true, retry: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mailer := &biztest.Mailer{Fail: tt.mailerFail}
			svc := newService(&biztest.Queue{}, mailer)
			q := NewQueue(func() *service.MailService { return svc })

			// Topic、Partition、Offset 是消息的位置，重复投递、从死信重新处理时都一样
			msg := mqueue.TopicMessage{
				Message: mqueue.Message{Key: "gopher@example.com", Value: []byte(tt.value)},
				Topic:   "mail.send", Partition: 1, Offset: 7, Attempt: 1,
			}
			err := q.Deliver(context.Background(), msg)
			switch {
			case tt.permanent:
				require.Error(t, err)
				assert.True(t, mqueue.IsPermanent(err), "goes straight to the dead letter topic: %v", err)
			case tt.retry:
				require.ErrorIs(t, err, biztest.ErrMailer)
				assert.False(t, mqueue.IsPermanent(err), "retried")
			default:
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, mailer.Sent())
		})
	}
}
