package mqueue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/mtenant"
)

// SendResult 是一条消息发送后的结果：写到了哪个分区的哪个位置，对应 Kafka 的 RecordMetadata。
// 和处理时 TopicMessage 的 Partition、Offset 一样，可以记进日志，把发送和处理对上。
type SendResult struct {
	// Partition 是消息写到的分区。
	Partition int
	// Offset 是消息在分区里的位置。
	Offset int64
}

// Producer 是一个生产者：配置里的一组发送参数，用 Connection.Producer 取得，可以并发使用。
// 它不绑定 topic：可以发到所在连接上声明过的任何业务 topic，发到哪个在发送时给。
type Producer struct {
	conn    *Connection
	name    string
	timeout time.Duration
}

// Name 返回生产者名。
func (p *Producer) Name() string { return p.name }

// Send 同步发送 msgs 到 topic，返回每条消息写到的分区和位置，顺序和 msgs 一致。同一个 key 的消息进同一个分区，
// 没有 key 的由后端分散到各个分区。ctx 里有租户 ID（mtenant.WithID）时随消息带过去，处理时放回处理函数的 ctx。
//
// 返回 nil 时消息都已经按生产者的参数写入：Kafka 上 acks 是 all 的，所有同步副本都写入了；数据库上事务已经提交。
// 最多等 delivery_timeout，ctx 的截止时间更早时以它为准。
//
// 发送前先检查，有一项不过就一条都不发：topic 没有在这个连接上声明，或者是某个消费组的死信 topic，返回 ErrTopicNotAllowed；
// 有消息用了 mqueue 自己的 header，返回 ErrReservedHeader；有消息超过 MaxMessageBytes，返回 ErrMessageTooLarge；
// ctx 里的租户 ID 不合法，返回包装 mtenant.ErrInvalidID 的错误。
// topic 在后端里不存在时返回 ErrTopicNotFound，一条都不发，也不会把它建出来。
//
// 因为超时、ctx 结束、后端不通返回错误时没有结果，消息可能已经写进了任意几条，Kafka 上还可能过一会儿才写进去，
// 从发送算起最多 delivery_timeout。mqueue 不替调用方重发：要不要重发由调用方定，
// 重发造成的重复由处理函数去重。msgs 为空时什么都不做，返回 nil, nil。
func (p *Producer) Send(ctx context.Context, topic string, msgs ...Message) ([]SendResult, error) {
	c := p.conn
	if _, ok := c.topicIndex[topic]; !ok {
		return nil, fmt.Errorf("mqueue: send to %s: %w: it is not declared in queue[%s].topics", topic, ErrTopicNotAllowed, c.name)
	}
	if owner, dead := c.deadTopics[topic]; dead {
		return nil, fmt.Errorf("mqueue: send to %s: %w: it is the dead letter topic of consumer group %s", topic, ErrTopicNotAllowed, owner)
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	tenant, err := mtenant.ID(ctx)
	if err != nil && !errors.Is(err, mtenant.ErrNotFound) {
		return nil, fmt.Errorf("mqueue: send to %s: %w", topic, err)
	}
	records := make([]Record, len(msgs))
	for i, msg := range msgs {
		for k := range msg.Headers {
			if reservedHeader(k) {
				return nil, fmt.Errorf("mqueue: send to %s: %w %q, headers starting with %q and %q are set by mqueue",
					topic, ErrReservedHeader, k, HeaderPrefix, HeaderTenant)
			}
		}
		headers := encodeHeaders(msg.Headers, tenant)
		if n := messageSize(msg.Key, msg.Value, headers); n > MaxMessageBytes {
			return nil, fmt.Errorf("mqueue: send to %s: %w: message %d has %d bytes, at most %d", topic, ErrMessageTooLarge, i, n, MaxMessageBytes)
		}
		records[i] = Record{Topic: topic, Key: msg.Key, Value: msg.Value, Headers: headers}
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	if err := c.conn.Send(ctx, p.name, records); err != nil {
		return nil, fmt.Errorf("mqueue: send to %s: %w", topic, err)
	}
	out := make([]SendResult, len(records))
	for i, r := range records {
		out[i] = SendResult{Partition: r.Partition, Offset: r.Offset}
	}
	return out, nil
}
