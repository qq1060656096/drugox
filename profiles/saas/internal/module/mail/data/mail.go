// Package data 是 mail 模块的数据层：用消息队列的 topic 实现 biz.MailQueue，用日志实现 biz.Mailer。
//
// 消息的格式由本包决定：key 是收件人，内容是 record 的 JSON。entry 包的 Queue 按同样的格式读
// （service.DeliverInput 的 json 标签和 record 一致），改格式时两边一起改；队列里还有旧格式的消息时，
// 消费者要能同时处理新旧两种。
package data

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
)

// record 是队列里一封邮件的格式（JSON）。
type record struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// Publisher 是发送消息的 topic，*mqueue.Topic 实现了它，测试里换成假的。
type Publisher interface {
	PublishJSON(ctx context.Context, key string, v any) (mqueue.PublishResult, error)
}

// topicQueue 是 biz.MailQueue 的实现：每封邮件发送成 topic 上的一条消息。
type topicQueue struct {
	topic Publisher
}

// NewMailQueue 返回往 topic 发送邮件的 biz.MailQueue。模块里 topic 是 a.Queue.MustTopic("mail_send")。
func NewMailQueue(topic Publisher) biz.MailQueue {
	return &topicQueue{topic: topic}
}

// Publish 把 m 发送成一条消息：key 是收件人，同一个收件人的邮件写到同一个分区。
func (q *topicQueue) Publish(ctx context.Context, m biz.Mail) (biz.Receipt, error) {
	r, err := q.topic.PublishJSON(ctx, m.To, record{To: m.To, Subject: m.Subject, Body: m.Body})
	if err != nil {
		return biz.Receipt{}, fmt.Errorf("publish mail: %w", err)
	}
	return biz.Receipt{Partition: r.Partition, Position: r.Position}, nil
}

// logMailer 是 biz.Mailer 的示例实现：不真的发送，只记一条日志。
type logMailer struct {
	log *slog.Logger
}

// NewLogMailer 返回只把邮件记进 log 的 biz.Mailer。实际项目里换成 SMTP 或邮件服务商的 API，
// 客户端放在 internal/infra/<用途>/（如 internal/infra/smtp），把 m.ID 作为幂等键或 Message-ID 交给它去重。
func NewLogMailer(log *slog.Logger) biz.Mailer {
	return &logMailer{log: log}
}

// Send 记一条 mail sent 日志：收件人、标题和 ID，不记正文。
func (l *logMailer) Send(ctx context.Context, m biz.Mail) error {
	l.log.InfoContext(ctx, "mail sent", slog.String("id", m.ID), slog.String("to", m.To), slog.String("subject", m.Subject))
	return nil
}
