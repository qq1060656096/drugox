package kafka

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/qq1060656096/drugox/mqueue"
)

// Send 实现 mqueue.Conn：用生产者 producer 的客户端写入 records，按它的 acks 等到确认后返回。
// 写入成功后记录的时间截到毫秒（Kafka 保存的精度），和消费时读到的一样；topic 的 message.timestamp.type 是
// LogAppendTime 时，消费时读到的是 broker 写入的时间。
func (c *conn) Send(ctx context.Context, producer string, records []mqueue.Record) error {
	cl, ok := c.producers[producer]
	if !ok {
		return fmt.Errorf("producer %q is not configured", producer)
	}
	return c.produce(ctx, cl, records)
}

// SendDeadLetter 实现 mqueue.Conn：用写死信的客户端写入，固定等所有同步副本确认。
//
// 别的系统写的消息可能超过 mqueue.MaxMessageBytes，常驻的客户端放不下。这样的死信另建一个上限更大的临时客户端来写，
// 写完关掉：不和别的分区同时写的死信合成一批，免得几条加起来超过死信 topic 的 max.message.bytes。
// 超过 max.message.bytes 时返回的错误指出要调大哪一项；调大以后再写就能成功，不用重启。
func (c *conn) SendDeadLetter(ctx context.Context, records []mqueue.Record) error {
	cl := c.dead
	size := largest(records)
	if size > mqueue.MaxMessageBytes {
		large, err := newDeadLetterProducer(c.base, maxLargeBatchBytes)
		if err != nil {
			return err
		}
		defer large.Close()
		cl = large
	}
	err := c.produce(ctx, cl, records)
	if errors.Is(err, kerr.MessageTooLarge) {
		return fmt.Errorf("the message has %d bytes, raise max.message.bytes of topic %s: %w", size, records[0].Topic, err)
	}
	return err
}

// largest 返回 records 里最大的一条的字节数：key、内容和所有 header 的名字、值之和。
func largest(records []mqueue.Record) int {
	size := 0
	for _, r := range records {
		n := len(r.Key) + len(r.Value)
		for _, h := range r.Headers {
			n += len(h.Key) + len(h.Value)
		}
		size = max(size, n)
	}
	return size
}

// produce 用客户端 cl 同步写入 records。先确认 topic 在 broker 里存在：不存在时马上返回 ErrTopicNotFound，
// 一条都不写；否则 franz-go 要反复查几次元数据才放弃。
//
// ctx 结束时马上返回错误，这时消息可能已经写进去了，也可能还在 franz-go 的缓冲里等着发，之后才写进去：
// 见 produceAll。
func (c *conn) produce(ctx context.Context, cl *kgo.Client, records []mqueue.Record) error {
	if len(records) == 0 {
		return nil
	}
	if err := c.requireKnown(ctx, records); err != nil {
		return err
	}
	krs := make([]*kgo.Record, len(records))
	for i, r := range records {
		kr := &kgo.Record{Topic: r.Topic, Value: r.Value}
		if r.Key != "" {
			kr.Key = []byte(r.Key) // 没有 key 时保持 nil，由分区器分散到各个分区
		}
		if kr.Value == nil {
			kr.Value = []byte{} // 写成长度为 0 的值而不是 null：在 compact 的 topic 里 null 表示删除这个 key
		}
		for _, h := range r.Headers {
			kr.Headers = append(kr.Headers, kgo.RecordHeader{Key: h.Key, Value: h.Value})
		}
		krs[i] = kr
	}
	if err := produceAll(ctx, cl, krs); err != nil {
		if errors.Is(err, kerr.UnknownTopicOrPartition) { // 确认过存在之后被删掉了
			for _, r := range records {
				c.known.Delete(r.Topic)
			}
			return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, records[0].Topic)
		}
		if ctx.Err() != nil {
			return fmt.Errorf("not acknowledged in time, the messages may or may not have been written: %w", err)
		}
		return err
	}
	for i, kr := range krs {
		records[i].Partition = int(kr.Partition)
		records[i].Offset = kr.Offset
		records[i].Time = kr.Timestamp.Truncate(time.Millisecond)
	}
	return nil
}

// produceAll 用 cl 写入 krs，等到每条都有了结果或者 ctx 结束：都写入成功返回 nil，否则返回第一个错误；
// ctx 先结束时返回 ctx.Err()，不再等。只有返回 nil 时 krs 的分区、offset 才可以读。
//
// 记录不带着 ctx 的取消交给 franz-go：同一个分区里排在最前面的记录的 ctx 一结束，franz-go 就让这个分区缓冲着的记录
// 全部失败，Kafka 变慢或短暂断开时，一个客户端断开会连累别的请求的消息。所以 ctx 结束后，已经交给 franz-go 的记录
// 照常发，最多到客户端的 RecordDeliveryTimeout；还没交给它的不再发。
//
// 交给 franz-go 放在另一个 goroutine 里做：缓冲满了时 Produce 一直阻塞到有空位，ctx 结束也不返回。
func produceAll(ctx context.Context, cl *kgo.Client, krs []*kgo.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	errs := make([]error, len(krs))
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i, kr := range krs {
			if errs[i] = ctx.Err(); errs[i] != nil {
				break
			}
			wg.Add(1)
			cl.Produce(context.WithoutCancel(ctx), kr, func(_ *kgo.Record, err error) {
				errs[i] = err
				wg.Done()
			})
		}
		wg.Wait()
	}()
	select {
	case <-done:
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// requireKnown 确认 records 要写的 topic 在 broker 里都存在，不存在时返回包装 mqueue.ErrTopicNotFound 的错误。
// 确认过的记下来，之后不再查。
func (c *conn) requireKnown(ctx context.Context, records []mqueue.Record) error {
	var unknown []string
	for _, r := range records {
		if _, ok := c.known.Load(r.Topic); !ok && !slices.Contains(unknown, r.Topic) {
			unknown = append(unknown, r.Topic)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	parts, err := c.describe(ctx, unknown)
	if err != nil {
		return err
	}
	for _, name := range unknown {
		if _, ok := parts[name]; !ok {
			return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, name)
		}
		c.known.Store(name, struct{}{})
	}
	return nil
}
