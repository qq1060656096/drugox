package mqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/qq1060656096/drugox/mtenant"
)

var (
	// ErrMessageTooLarge 表示消息超过了 MaxMessageBytes。
	ErrMessageTooLarge = errors.New("mqueue: message too large")
	// ErrReservedHeader 表示消息用了 mqueue 自己的 header：以 HeaderPrefix 开头，或者是 HeaderTenant。
	ErrReservedHeader = errors.New("mqueue: reserved header")
)

// PublishResult 是一条消息发送后的结果：写到了哪个分区的哪个位置，对应 Kafka 的 RecordMetadata。
type PublishResult struct {
	// Partition 是消息写到的分区。
	Partition int
	// Position 是消息在分区里的位置，和处理时 Message.Position 的值一样，格式由驱动决定。
	Position string
	// Time 是消息的时间：发送时 Message.Time 为零值时是发送的时间。Kafka 只保存到毫秒，处理时读到的会去掉毫秒以下的部分。
	Time time.Time
}

// Topic 是一个可以发送消息的 topic，用 Manager.Topic 取得，可以并发使用。
type Topic struct {
	name       string
	partitions int
	conn       Conn
	next       atomic.Uint64 // 没有 key 的消息轮流写到各个分区
}

// Name 返回 topic 名。
func (t *Topic) Name() string { return t.name }

// Partitions 返回配置里的分区数。
func (t *Topic) Partitions() int { return t.partitions }

// Publish 同步发送 msgs，返回每条消息写到的分区和位置，顺序和 msgs 一致。同一个 key 的消息写到同一个分区，
// 没有 key 的消息轮流写到各个分区。ctx 里有租户 ID（mtenant.WithID）时随消息一起发送，处理时放回处理函数的 ctx。
//
// 返回的错误为 nil 时消息都已经持久化。返回错误时没有结果，消息可能已经写入了一部分，要不要重发由调用方决定，
// 重发造成的重复由处理函数的幂等来处理。有消息超过 MaxMessageBytes 或使用了 mqueue 自己的 header（HeaderPrefix 开头或
// HeaderTenant）时，一条都不发送，返回 ErrMessageTooLarge 或 ErrReservedHeader。msgs 为空时什么都不做，返回 nil, nil。
func (t *Topic) Publish(ctx context.Context, msgs ...Message) ([]PublishResult, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	tenantID, _ := mtenant.IDFromContext(ctx)
	now := time.Now()
	records := make([]Record, len(msgs))
	for i, msg := range msgs {
		for _, h := range msg.Headers {
			if reservedHeader(h.Key) {
				return nil, fmt.Errorf("mqueue: publish to %s: %w %q, headers starting with %q and %q are set by mqueue", t.name, ErrReservedHeader, h.Key, HeaderPrefix, HeaderTenant)
			}
		}
		headers := msg.Headers
		if tenantID != "" {
			headers = append(slices.Clip(headers), Header{Key: HeaderTenant, Value: []byte(tenantID)})
		}
		if n := messageSize(msg.Key, msg.Value, headers); n > MaxMessageBytes {
			return nil, fmt.Errorf("mqueue: publish to %s: %w: %d bytes, at most %d", t.name, ErrMessageTooLarge, n, MaxMessageBytes)
		}
		ts := msg.Time
		if ts.IsZero() {
			ts = now
		}
		records[i] = Record{Topic: t.name, Partition: t.partition(msg.Key), Key: msg.Key, Value: msg.Value, Headers: headers, Time: ts}
	}
	if err := t.conn.Publish(ctx, records); err != nil {
		return nil, fmt.Errorf("mqueue: publish to %s: %w", t.name, err)
	}
	out := make([]PublishResult, len(records))
	for i, r := range records {
		out[i] = PublishResult{Partition: r.Partition, Position: r.Position, Time: r.Time}
	}
	return out, nil
}

// PublishJSON 把 v 编码成 JSON 作为 Value，以 key 发送一条消息，返回它写到的分区和位置，见 Publish。
func (t *Topic) PublishJSON(ctx context.Context, key string, v any) (PublishResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return PublishResult{}, fmt.Errorf("mqueue: publish to %s: encode json: %w", t.name, err)
	}
	p, err := t.Publish(ctx, Message{Key: key, Value: b})
	if err != nil {
		return PublishResult{}, err
	}
	return p[0], nil
}

// partition 返回 key 应该写到的分区：有 key 时按 key 哈希，没有 key 时轮流。
func (t *Topic) partition(key string) int {
	if key == "" {
		return int((t.next.Add(1) - 1) % uint64(t.partitions))
	}
	return keyPartition(key, t.partitions)
}
