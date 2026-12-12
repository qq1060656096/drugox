package mqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/qq1060656096/drugox/mlog"
)

// ErrNoDeadLetterTopic 表示消费者没有死信 topic（dead_letter_topic 为空），没有死信可以查看、处理。
var ErrNoDeadLetterTopic = errors.New("mqueue: consumer has no dead letter topic")

// ErrDeadLetterNotFound 表示死信 topic 的这个分区里没有这个位置的死信，可能已经按保留时间删掉了。
var ErrDeadLetterNotFound = errors.New("mqueue: dead letter not found")

// deadLetterBatch 是查看、搬运、跳过死信时一次读的条数。
const deadLetterBatch = 100

// DeadLetterGroup 返回记录消费者 consumer 的死信处理到哪里的消费组名：消费者名加 .dead_letter。
// 游标是这个消费组在死信 topic 上的提交位置：之前的死信已经处理过（重新处理或跳过），之后的还没处理。
// 不用消费者自己的消费组，因为 Kafka 不允许从外部给有成员在运行的消费组提交位置；消费者名里不能有点，不会和别的消费者重名。
func DeadLetterGroup(consumer string) string { return consumer + ".dead_letter" }

// DeadLetter 是死信 topic 里的一条死信。
type DeadLetter struct {
	// Partition 是死信在死信 topic 里的分区号。
	Partition int
	// Position 是死信在分区里的位置。
	Position string
	// Time 是转进死信的时间。
	Time time.Time
	// Message 是原消息：Topic、Partition、Position、Time 是最初发送时的，Headers 只有业务 header，Attempt 为 0。
	Message Message
	// Attempts 是转进死信之前一共处理了几次。
	Attempts int
	// Error 是最后一次处理的错误信息，最多 MaxErrorBytes 字节。
	Error string
	// Tenant 是发送时 ctx 里的租户 ID，没有时为空。
	Tenant string
}

// DeadLetterFilter 选出要查看、处理的死信：还没处理的死信按分区、位置排好序后的前 Limit 条。
type DeadLetterFilter struct {
	// Partitions 只选死信 topic 的这些分区，为空表示所有分区。
	Partitions []int
	// Limit 是最多选几条，0 表示全部。全部以开始时还没处理的为准，处理过程中新转进来的死信不算。
	Limit int
}

// DeadLetterProgress 是 ReplayDeadLetters、SkipDeadLetters 在死信 topic 的一个分区上处理的死信。
type DeadLetterProgress struct {
	// Partition 是分区号。
	Partition int
	// Count 是处理了几条。
	Count int
	// Position 是处理到的位置（含），游标已经移到这里。
	Position string
}

// DeadLetterLag 返回消费者 name 在死信 topic 各分区上还没处理的死信：Committed 是游标（处理到的位置），
// Lag 是游标之后的条数，按分区排序。没有这个消费者时返回 ErrConsumerNotFound，没有死信 topic 时返回 ErrNoDeadLetterTopic。
func (m *Manager) DeadLetterLag(ctx context.Context, name string) ([]PartitionLag, error) {
	e, err := m.deadLetterConsumer(ctx, name)
	if err != nil {
		return nil, err
	}
	return m.conns[e.conn].Lag(ctx, DeadLetterGroup(name), []string{e.s.deadLetterTopic})
}

// DeadLetters 返回消费者 name 还没处理的死信里被 f 选中的，按分区、位置排序，不移动游标。
func (m *Manager) DeadLetters(ctx context.Context, name string, f DeadLetterFilter) ([]DeadLetter, error) {
	e, err := m.deadLetterConsumer(ctx, name)
	if err != nil {
		return nil, err
	}
	var out []DeadLetter
	err = m.eachPending(ctx, e, f, func(_ int, recs []Record) error {
		for _, r := range recs {
			out = append(out, decodeDeadLetter(r))
		}
		return nil
	})
	return out, err
}

// DeadLetter 返回消费者 name 的死信 topic 里分区 partition、位置 position 的那条死信，处理过的也可以查。
// 没有这条死信时返回 ErrDeadLetterNotFound。
func (m *Manager) DeadLetter(ctx context.Context, name string, partition int, position string) (DeadLetter, error) {
	e, err := m.deadLetterConsumer(ctx, name)
	if err != nil {
		return DeadLetter{}, err
	}
	dlq := e.s.deadLetterTopic
	if err := m.checkPartition(dlq, partition); err != nil {
		return DeadLetter{}, err
	}
	recs, err := m.conns[e.conn].Read(ctx, dlq, partition, position, 1)
	if err != nil {
		return DeadLetter{}, fmt.Errorf("mqueue: read %s partition %d: %w", dlq, partition, err)
	}
	if len(recs) == 0 || recs[0].Position != position {
		return DeadLetter{}, fmt.Errorf("%w: %s partition %d position %s", ErrDeadLetterNotFound, dlq, partition, position)
	}
	return decodeDeadLetter(recs[0]), nil
}

// ReplayDeadLetters 把消费者 name 还没处理的死信里被 f 选中的写到它的第一个重试 topic，交给运行中的消费者按重试的流程
// 再处理：过了这一档的延迟后处理一次，失败时按剩下的重试档位再试，最后还失败就再进死信。消息的 header、租户 ID、
// 最初的 topic 和位置都保留，处理次数接着累加。每写完一批就把游标移到这批的最后一条，中途出错时已经写过去的不会重复，
// 返回已经处理的和错误。消费者没有重试 topic 时返回错误：死信要回到这个消费者自己的 topic，不能写回别人也在读的原 topic。
func (m *Manager) ReplayDeadLetters(ctx context.Context, name string, f DeadLetterFilter) ([]DeadLetterProgress, error) {
	e, err := m.deadLetterConsumer(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(e.s.retry) == 0 {
		return nil, fmt.Errorf("mqueue: consumer %s has no retry topic, replay moves dead letters to its first retry topic: add one to queue.consumers.%s.retry",
			name, name)
	}
	retry := m.topics[e.s.retry[0].Topic]
	if err := m.CheckTopics(ctx, retry.name); err != nil {
		return nil, err
	}
	conn := m.conns[e.conn]
	progress, err := m.advance(ctx, e, f, func(_ int, recs []Record) error {
		now := time.Now()
		out := make([]Record, len(recs))
		for i, r := range recs {
			msg, o := decodeRecord(r)
			out[i] = Record{
				Topic:     retry.name,
				Partition: retry.partition(msg.Key),
				Key:       msg.Key,
				Value:     msg.Value,
				Headers:   forwardHeaders(msg, o, o.attempts, "", nil),
				Time:      now, // 重试按写入的时间计算到期时间
			}
		}
		if err := conn.Publish(ctx, out); err != nil {
			return fmt.Errorf("mqueue: write dead letters to %s: %w", retry.name, err)
		}
		return nil
	})
	m.logAdvance(ctx, "dead letters replayed", name, progress, err, slog.String("retry_topic", retry.name))
	return progress, err
}

// SkipDeadLetters 不处理，把消费者 name 还没处理的死信里被 f 选中的标为已处理（移动游标）。死信本身留在死信 topic 里，
// 按保留时间删除，还可以用 DeadLetter 查看。返回已经处理的和错误。
func (m *Manager) SkipDeadLetters(ctx context.Context, name string, f DeadLetterFilter) ([]DeadLetterProgress, error) {
	e, err := m.deadLetterConsumer(ctx, name)
	if err != nil {
		return nil, err
	}
	progress, err := m.advance(ctx, e, f, func(int, []Record) error { return nil })
	m.logAdvance(ctx, "dead letters skipped", name, progress, err)
	return progress, err
}

// deadLetterConsumer 返回有死信 topic 的消费者 name，并检查死信 topic 在后端里和配置一致。
func (m *Manager) deadLetterConsumer(ctx context.Context, name string) (*consumerEntry, error) {
	e, ok := m.consumers[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrConsumerNotFound, name)
	}
	if e.s.deadLetterTopic == "" {
		return nil, fmt.Errorf("%w: %s", ErrNoDeadLetterTopic, name)
	}
	if err := m.CheckTopics(ctx, e.s.deadLetterTopic); err != nil {
		return nil, err
	}
	return e, nil
}

// checkPartition 检查 topic 有分区 partition。
func (m *Manager) checkPartition(topic string, partition int) error {
	if n := m.topics[topic].partitions; partition < 0 || partition >= n {
		return fmt.Errorf("mqueue: topic %s has no partition %d, it has %d", topic, partition, n)
	}
	return nil
}

// advance 把选中的死信一批一批交给 fn，fn 成功后把游标移到这批的最后一条，返回每个分区处理了多少。
func (m *Manager) advance(ctx context.Context, e *consumerEntry, f DeadLetterFilter, fn func(partition int, recs []Record) error) ([]DeadLetterProgress, error) {
	conn, dlq, group := m.conns[e.conn], e.s.deadLetterTopic, DeadLetterGroup(e.c.Name)
	var progress []DeadLetterProgress
	err := m.eachPending(ctx, e, f, func(partition int, recs []Record) error {
		if err := fn(partition, recs); err != nil {
			return err
		}
		last := recs[len(recs)-1].Position
		if err := conn.CommitOffset(ctx, group, dlq, partition, last); err != nil {
			return fmt.Errorf("mqueue: move the dead letter cursor of %s partition %d to %s: %w", dlq, partition, last, err)
		}
		if n := len(progress); n > 0 && progress[n-1].Partition == partition {
			progress[n-1].Count += len(recs)
			progress[n-1].Position = last
		} else {
			progress = append(progress, DeadLetterProgress{Partition: partition, Count: len(recs), Position: last})
		}
		return nil
	})
	return progress, err
}

// eachPending 按分区、位置的顺序把被 f 选中的、还没处理的死信一批一批交给 fn，fn 返回错误时停止。
// 每个分区最多处理开始时游标之后的条数，处理过程中新转进来的死信不算。
func (m *Manager) eachPending(ctx context.Context, e *consumerEntry, f DeadLetterFilter, fn func(partition int, recs []Record) error) error {
	dlq := e.s.deadLetterTopic
	wanted := make(map[int]bool, len(f.Partitions))
	for _, p := range f.Partitions {
		if err := m.checkPartition(dlq, p); err != nil {
			return err
		}
		wanted[p] = true
	}
	if f.Limit < 0 {
		return fmt.Errorf("mqueue: dead letter limit must not be negative, got %d", f.Limit)
	}
	conn := m.conns[e.conn]
	lags, err := conn.Lag(ctx, DeadLetterGroup(e.c.Name), []string{dlq})
	if err != nil {
		return fmt.Errorf("mqueue: read the dead letter cursor of %s: %w", dlq, err)
	}
	left := f.Limit // 还能选几条，f.Limit 为 0 时不限
	for _, l := range lags {
		if len(wanted) > 0 && !wanted[l.Partition] {
			continue
		}
		n := l.Lag
		from := l.Committed
		for n > 0 && (f.Limit == 0 || left > 0) {
			want := int(min(n, deadLetterBatch))
			if f.Limit > 0 {
				want = min(want, left)
			}
			// 从游标开始读（含），游标那条还在时去掉；它已经按保留时间删掉时，读到的都在游标之后
			recs, err := conn.Read(ctx, dlq, l.Partition, from, want+1)
			if err != nil {
				return fmt.Errorf("mqueue: read %s partition %d: %w", dlq, l.Partition, err)
			}
			if from != "" && len(recs) > 0 && recs[0].Position == from {
				recs = recs[1:]
			}
			recs = recs[:min(len(recs), want)]
			if len(recs) == 0 {
				break
			}
			if err := fn(l.Partition, recs); err != nil {
				return err
			}
			from = recs[len(recs)-1].Position
			n -= int64(len(recs))
			left -= len(recs)
		}
	}
	return nil
}

// logAdvance 记下重新处理、跳过了哪些死信，用于事后追查；中途出错时记下已经处理的部分和错误。
// 一条都没处理时不记：错误已经返回给调用方，没有改变什么。
func (m *Manager) logAdvance(ctx context.Context, msg, consumer string, progress []DeadLetterProgress, err error, attrs ...slog.Attr) {
	total := 0
	for _, p := range progress {
		total += p.Count
	}
	if total == 0 {
		return
	}
	attrs = append(attrs, slog.String("consumer", consumer), slog.Int("count", total))
	for _, p := range progress {
		attrs = append(attrs, slog.Group(fmt.Sprintf("partition_%d", p.Partition), slog.Int("count", p.Count), slog.String("position", p.Position)))
	}
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelError
		attrs = append(attrs, mlog.Err(err))
	}
	m.logger.LogAttrs(ctx, level, msg, attrs...)
}

// decodeDeadLetter 把死信 topic 里的记录转成 DeadLetter。
func decodeDeadLetter(r Record) DeadLetter {
	msg, o := decodeRecord(r)
	return DeadLetter{
		Partition: r.Partition,
		Position:  r.Position,
		Time:      r.Time,
		Message:   msg,
		Attempts:  o.attempts,
		Error:     o.cause,
		Tenant:    o.tenant,
	}
}
