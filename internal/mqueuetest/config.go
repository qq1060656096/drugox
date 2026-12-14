package mqueuetest

import (
	"time"

	"github.com/qq1060656096/drugox/mqueue"
)

// Ptr 返回指向 v 的指针，写配置里用指针的必填项时用。
func Ptr[T any](v T) *T { return &v }

// Topic 返回一个 topic 的声明。
func Topic(name string, partitions int, retention time.Duration) mqueue.TopicConfig {
	return mqueue.TopicConfig{Name: name, Partitions: &partitions, Retention: &retention}
}

// Producer 返回一个生产者：delivery_timeout 是 30 秒，options 是后端自己的参数。
func Producer(name string, options map[string]any) mqueue.ProducerConfig {
	return mqueue.ProducerConfig{Name: name, DeliveryTimeout: Ptr(30 * time.Second), Options: options}
}

// Group 返回一个消费组，各项填好了测试里常用的值：从 earliest 开始，每条处理完立即提交，只处理一次，
// 失败了丢弃。要别的值时在返回值上改，或者用 DeadLetter。
func Group(groupID string, topics ...string) mqueue.ConsumerConfig {
	return mqueue.ConsumerConfig{
		GroupID:            groupID,
		Topics:             topics,
		AutoOffsetReset:    string(mqueue.OffsetEarliest),
		SessionTimeout:     Ptr(10 * time.Second),
		AutoCommitInterval: Ptr(time.Duration(0)),
		HandleTimeout:      Ptr(10 * time.Second),
		Attempts:           Ptr(1),
		Backoff:            Ptr(time.Duration(0)),
		OnExhausted:        string(mqueue.ExhaustedDrop),
	}
}

// DeadLetter 把消费组 c 改成失败后进死信：死信 topic 是 topic，死信消费组是 c.GroupID 加 ".dead-letter"。
func DeadLetter(c mqueue.ConsumerConfig, topic string) mqueue.ConsumerConfig {
	c.OnExhausted = string(mqueue.ExhaustedDeadLetter)
	c.DeadLetterTopic = topic
	c.DeadLetterGroupID = c.GroupID + ".dead-letter"
	return c
}

// MemoryConnection 返回一个用 memory 驱动的连接，store 是存储名。
func MemoryConnection(name, store string) mqueue.ConnectionConfig {
	return mqueue.ConnectionConfig{
		Name:       name,
		Connection: mqueue.BackendConfig{Driver: MemoryDriver, Options: map[string]any{"store": store}},
	}
}
