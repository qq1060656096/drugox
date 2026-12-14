package data

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
)

// producer 只保留发送所需的方法，正式运行时由 *mqueue.Producer 实现。
type producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

type publisher struct {
	producer producer
	topic    string
}

// NewPublisher 返回用生产者 p 把导入请求发送到 topic 的发送器。
func NewPublisher(p producer, topic string) biz.ImportQueue {
	return &publisher{producer: p, topic: topic}
}

// Publish 每本书编码成一条消息，整批只调用一次同步 Send。
func (p *publisher) Publish(ctx context.Context, items []biz.ImportItem) error {
	msgs := make([]mqueue.Message, len(items))
	for i, item := range items {
		value, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("book: encode import: %w", err)
		}
		msgs[i] = mqueue.Message{Key: item.ISBN, Value: value}
	}
	if _, err := p.producer.Send(ctx, p.topic, msgs...); err != nil {
		return fmt.Errorf("book: send imports: %w", err)
	}
	return nil
}
