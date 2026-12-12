// Package data 是 webhook 模块的数据层：用消息队列的 topic 实现 biz.EventQueue。
//
// 消息的格式由本包决定：key 是来源，内容是原样的请求体，没有 header。entry 包的 Queue 按同样的格式读，
// 改格式时两边一起改；队列里还有旧格式的消息时，消费者要能同时处理新旧两种。
package data

import (
	"context"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
)

// Publisher 是发送消息的 topic，*mqueue.Topic 实现了它，测试里换成假的。
type Publisher interface {
	Publish(ctx context.Context, msgs ...mqueue.Message) ([]mqueue.PublishResult, error)
}

// topicQueue 是 biz.EventQueue 的实现：每个事件发送成 topic 上的一条消息。
type topicQueue struct {
	topic Publisher
}

// NewEventQueue 返回往 topic 发送事件的 biz.EventQueue。模块里 topic 是 a.Queue.MustTopic("webhook_received")。
func NewEventQueue(topic Publisher) biz.EventQueue {
	return &topicQueue{topic: topic}
}

// Publish 把 ev 发送成一条消息：key 是来源，同一个来源的消息写到同一个分区。
func (q *topicQueue) Publish(ctx context.Context, ev biz.Event) (biz.Receipt, error) {
	rs, err := q.topic.Publish(ctx, mqueue.Message{Key: ev.Source, Value: ev.Body})
	if err != nil {
		return biz.Receipt{}, fmt.Errorf("publish webhook from %s: %w", ev.Source, err)
	}
	return biz.Receipt{Partition: rs[0].Partition, Position: rs[0].Position}, nil
}
