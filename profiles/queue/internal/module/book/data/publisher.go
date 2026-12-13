package data

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
)

// topic 只保留发送所需的方法，正式运行时由 *mqueue.Topic 实现。
type topic interface {
	Publish(context.Context, ...mqueue.Message) ([]mqueue.PublishResult, error)
}

type publisher struct{ topic topic }

// NewPublisher 返回将导入请求写进指定 topic 的发送器。
func NewPublisher(t topic) biz.ImportQueue { return &publisher{topic: t} }

// Publish 每本书编码成一条消息，整批只调用一次同步 Publish。
func (p *publisher) Publish(ctx context.Context, items []biz.ImportItem) error {
	msgs := make([]mqueue.Message, len(items))
	for i, item := range items {
		value, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("book: encode import: %w", err)
		}
		msgs[i] = mqueue.Message{Key: item.ISBN, Value: value}
	}
	if _, err := p.topic.Publish(ctx, msgs...); err != nil {
		return fmt.Errorf("book: publish imports: %w", err)
	}
	return nil
}
