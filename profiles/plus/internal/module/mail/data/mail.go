// Package data 是 mail 模块的数据层：用消息队列的生产者实现 biz.MailQueue，用日志实现 biz.Mailer。
//
// 消息的格式由本包决定：key 是收件人，内容是 record 的 JSON。entry 包的 Queue 按同样的格式读
// （service.DeliverInput 的 json 标签和 record 一致），改格式时两边一起改；队列里还有旧格式的消息时，
// 处理函数要能同时处理新旧两种。
package data

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/mail/biz"
)

// record 是队列里一封邮件的格式（JSON）。
type record struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// Sender 是发送消息的生产者，*mqueue.Producer 实现了它，测试里换成假的。
type Sender interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// producerQueue 是 biz.MailQueue 的实现：每封邮件发送成 topic 上的一条消息。
type producerQueue struct {
	producer Sender
	topic    string
}

// NewMailQueue 返回用 producer 把邮件发送到 topic 的 biz.MailQueue。
// 模块里 producer 是 a.Queue.MustConnection("main").MustProducer("mail")，topic 是 mail.send。
func NewMailQueue(producer Sender, topic string) biz.MailQueue {
	return &producerQueue{producer: producer, topic: topic}
}

// Publish 把 m 发送成一条消息：key 是收件人，同一个收件人的邮件写到同一个分区。
func (q *producerQueue) Publish(ctx context.Context, m biz.Mail) (biz.Receipt, error) {
	b, err := json.Marshal(record{To: m.To, Subject: m.Subject, Body: m.Body})
	if err != nil {
		return biz.Receipt{}, fmt.Errorf("encode mail: %w", err)
	}
	rs, err := q.producer.Send(ctx, q.topic, mqueue.Message{Key: m.To, Value: b})
	if err != nil {
		return biz.Receipt{}, fmt.Errorf("publish mail: %w", err)
	}
	return biz.Receipt{Partition: rs[0].Partition, Offset: rs[0].Offset}, nil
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
