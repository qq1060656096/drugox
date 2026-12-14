package mqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/qq1060656096/drugox/mlog"
)

var (
	// ErrNoDeadLetter 表示消费组的 on_exhausted 是 drop，没有死信可以查看、处理。
	ErrNoDeadLetter = errors.New("mqueue: consumer group has no dead letter topic")
	// ErrDeadLetterNotFound 表示死信 topic 的这个分区里没有这个位置的死信，可能已经按保留时间删掉了。
	ErrDeadLetterNotFound = errors.New("mqueue: dead letter not found")
)

// deadLetterBatch 是查看、跳过、重新处理死信时一次读的条数。
const deadLetterBatch = 100

// DeadLetter 是死信 topic 里的一条死信。
type DeadLetter struct {
	// Topic 是死信 topic。
	Topic string
	// Partition 是死信在死信 topic 上的分区。
	Partition int
	// Offset 是死信在死信 topic 上的位置。
	Offset int64
	// Time 是写进死信 topic 的时间，死信 topic 的保留时间从这时算。
	Time time.Time
	// Message 是原消息：Topic、Partition、Offset、Time 是最初发送时的，Headers 只有业务 header，Attempt 等于 Attempts。
	Message TopicMessage
	// GroupID 是处理失败的消费组。
	GroupID string
	// Attempts 是进死信之前一共处理了几次。
	Attempts int
	// Error 是最后一次处理的错误信息，最多 MaxErrorBytes 字节。
	Error string
	// Tenant 是发送时 ctx 里的租户 ID，没有时为空。
	Tenant string
}

// DeadLetterFilter 选出要查看、处理的死信：待处理的死信按分区、位置排好序后的前 Limit 条。
type DeadLetterFilter struct {
	// Partitions 只选死信 topic 的这些分区，为空表示所有分区。
	Partitions []int
	// Limit 是所有分区合计最多选几条，0 表示全部。全部以开始时待处理的为准，处理过程中新进来的死信不算。
	Limit int
}

// DeadLetterPending 是一个消费组在死信 topic 的一个分区上待处理的死信。
type DeadLetterPending struct {
	// Topic 是死信 topic。
	Topic string
	// Partition 是分区号。
	Partition int
	// Pending 是待处理的条数。
	Pending int64
	// Oldest 是最早一条待处理的死信写进死信 topic 的时间，没有待处理的死信时是零值。
	Oldest time.Time
}

// DeadLetterProgress 是 ReplayDeadLetters、SkipDeadLetters 在死信 topic 的一个分区上处理的死信。
type DeadLetterProgress struct {
	// Partition 是分区号。
	Partition int
	// Count 是处理了几条。
	Count int
	// Next 是游标现在的位置：它之前的都处理过了。
	Next int64
}

// DeadLetterError 是 ReplayDeadLetters 停在某一条死信上时返回的错误：处理函数这次还是失败了。
// 这条、同一个分区里它后面的、还没轮到的分区上的，都仍然待处理。
type DeadLetterError struct {
	// GroupID 是消费组。
	GroupID string
	// Topic 是死信 topic。
	Topic string
	// Partition 是这条死信在死信 topic 上的分区。
	Partition int
	// Offset 是这条死信在死信 topic 上的位置。
	Offset int64
	// Err 是处理函数返回的错误。
	Err error
}

// Error 实现 error。
func (e *DeadLetterError) Error() string {
	return fmt.Sprintf("mqueue: replay stopped at dead letter %s partition %d offset %d of consumer group %s: %v",
		e.Topic, e.Partition, e.Offset, e.GroupID, e.Err)
}

// Unwrap 返回处理函数返回的错误。
func (e *DeadLetterError) Unwrap() error { return e.Err }

// DeadLetterPending 返回消费组 groupID 在死信 topic 各分区上待处理的死信，按分区排序。
// 死信消费组在死信 topic 上提交的位置是游标：之前的处理过，之后的待处理；没有提交过时死信 topic 里的全部都待处理。
// 配置里没有这个消费组时返回 ErrGroupNotFound，它的 on_exhausted 是 drop 时返回 ErrNoDeadLetter。
func (c *Connection) DeadLetterPending(ctx context.Context, groupID string) ([]DeadLetterPending, error) {
	g, err := c.deadLetterGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	lags, err := c.cursor(ctx, g)
	if err != nil {
		return nil, err
	}
	out := make([]DeadLetterPending, len(lags))
	for i, l := range lags {
		out[i] = DeadLetterPending{Topic: g.deadTopic, Partition: l.Partition, Pending: l.Lag}
		if l.Lag == 0 {
			continue
		}
		recs, err := c.conn.Read(ctx, g.deadTopic, l.Partition, max(l.Committed, 0), 1)
		if err != nil {
			return nil, fmt.Errorf("mqueue: read %s partition %d on connection %s: %w", g.deadTopic, l.Partition, c.name, err)
		}
		if len(recs) > 0 {
			out[i].Oldest = recs[0].Time
		}
	}
	return out, nil
}

// DeadLetters 返回消费组 groupID 待处理的死信里被 f 选中的，按分区、位置排序，不移动游标。
func (c *Connection) DeadLetters(ctx context.Context, groupID string, f DeadLetterFilter) ([]DeadLetter, error) {
	g, err := c.deadLetterGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	var out []DeadLetter
	err = c.eachPending(ctx, g, f, func(_ int, recs []Record) error {
		for _, r := range recs {
			out = append(out, decodeDeadLetter(r))
		}
		return nil
	})
	return out, err
}

// DeadLetter 返回消费组 groupID 的死信 topic 里分区 partition、位置 offset 的那条死信，处理过的也可以查。
// 没有这条死信时返回 ErrDeadLetterNotFound。
func (c *Connection) DeadLetter(ctx context.Context, groupID string, partition int, offset int64) (DeadLetter, error) {
	g, err := c.deadLetterGroup(ctx, groupID)
	if err != nil {
		return DeadLetter{}, err
	}
	if offset < 0 {
		return DeadLetter{}, fmt.Errorf("mqueue: dead letter offset must not be negative, got %d", offset)
	}
	recs, err := c.conn.Read(ctx, g.deadTopic, partition, offset, 1)
	if err != nil {
		return DeadLetter{}, fmt.Errorf("mqueue: read %s partition %d on connection %s: %w", g.deadTopic, partition, c.name, err)
	}
	if len(recs) == 0 || recs[0].Offset != offset {
		return DeadLetter{}, fmt.Errorf("%w: %s partition %d offset %d", ErrDeadLetterNotFound, g.deadTopic, partition, offset)
	}
	return decodeDeadLetter(recs[0]), nil
}

// ReplayDeadLetters 把消费组 groupID 待处理的死信里被 f 选中的，按分区、位置的顺序一条一条交给这个消费组注册的处理函数，
// 每条调用一次，在调用方自己的进程里，不往任何 topic 写消息，不需要消费者在运行。处理函数的 ctx 带 handle_timeout、
// 租户和日志字段；收到的 TopicMessage 的 Topic、Partition、Offset、Time 是原消息的，Attempt 是死信上记的处理次数加 1。
// 成功一条，游标移过一条。
//
// 处理函数返回错误（包括 Permanent）或 panic 时停在这条上，返回 *DeadLetterError：不原地重试，不再写一条新的死信，
// 这条和它后面的仍然待处理。ctx 结束时，正在处理的那条等处理函数返回、成功的移过游标之后才返回 ctx.Err()。
// 两种情况都同时返回已经处理的。消费组没有注册消费者时返回包装 ErrInvalidConsumer 的错误。
//
// 一个消费组的死信同一时间只能由一个调用方处理：同时重新处理或跳过会重复处理、让游标来回移动。
func (c *Connection) ReplayDeadLetters(ctx context.Context, groupID string, f DeadLetterFilter) ([]DeadLetterProgress, error) {
	g, err := c.deadLetterGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	cs := c.consumer(groupID)
	if cs == nil {
		return nil, fmt.Errorf("%w: no consumer is registered for consumer group %s on connection %s, replay calls its handler",
			ErrInvalidConsumer, groupID, c.name)
	}
	ctx = mlog.WithAttrs(ctx, slog.String("group_id", g.id))
	var progress []DeadLetterProgress
	err = c.eachPending(ctx, g, f, func(partition int, recs []Record) error {
		for _, r := range recs {
			if err := ctx.Err(); err != nil {
				return err
			}
			dead, o := decodeRecord(r)
			msg := o.original(dead)
			msg.Attempt = o.attempts + 1
			hctx := mlog.WithAttrs(ctx, slog.String("topic", msg.Topic), slog.Int("partition", msg.Partition))
			if err := cs.call(messageContext(hctx, msg, o.tenant), msg, o.tenant); err != nil {
				c.logger.LogAttrs(ctx, slog.LevelError, "dead letter replay stopped",
					slog.String("dead_letter_topic", g.deadTopic), slog.Int("dead_letter_partition", r.Partition),
					slog.Int64("dead_letter_offset", r.Offset), mlog.Err(err))
				return &DeadLetterError{GroupID: g.id, Topic: g.deadTopic, Partition: r.Partition, Offset: r.Offset, Err: err}
			}
			// 处理函数已经成功，游标要移过去：换一个不会被取消的 ctx，停止信号不打断这一步
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
			err := c.moveCursor(cctx, g, partition, r.Offset+1)
			cancel()
			if err != nil {
				return err
			}
			progress = addProgress(progress, partition, 1, r.Offset+1)
		}
		return nil
	})
	c.logProgress(ctx, "dead letters replayed", progress)
	return progress, err
}

// SkipDeadLetters 不处理，只把游标移过消费组 groupID 待处理的死信里被 f 选中的。死信留在死信 topic 里，
// 到保留时间才删，还可以用 DeadLetter 查看。返回已经跳过的和错误。
func (c *Connection) SkipDeadLetters(ctx context.Context, groupID string, f DeadLetterFilter) ([]DeadLetterProgress, error) {
	g, err := c.deadLetterGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	ctx = mlog.WithAttrs(ctx, slog.String("group_id", g.id))
	var progress []DeadLetterProgress
	err = c.eachPending(ctx, g, f, func(partition int, recs []Record) error {
		next := recs[len(recs)-1].Offset + 1
		if err := c.moveCursor(ctx, g, partition, next); err != nil {
			return err
		}
		progress = addProgress(progress, partition, len(recs), next)
		return nil
	})
	c.logProgress(ctx, "dead letters skipped", progress)
	return progress, err
}

// deadLetterGroup 返回有死信的消费组 groupID，并检查它的死信 topic 在后端里存在。
func (c *Connection) deadLetterGroup(ctx context.Context, groupID string) (*group, error) {
	g, err := c.group(groupID)
	if err != nil {
		return nil, err
	}
	if g.onExhausted != ExhaustedDeadLetter {
		return nil, fmt.Errorf("%w: on_exhausted of consumer group %s on connection %s is %s", ErrNoDeadLetter, groupID, c.name, g.onExhausted)
	}
	if err := c.requireTopics(ctx, []string{g.deadTopic}); err != nil {
		return nil, err
	}
	return g, nil
}

// cursor 返回死信消费组在死信 topic 各分区上的游标和待处理的条数，按分区排序。
func (c *Connection) cursor(ctx context.Context, g *group) ([]PartitionLag, error) {
	lags, err := c.conn.Lag(ctx, g.deadGroup, []string{g.deadTopic})
	if err != nil {
		return nil, fmt.Errorf("mqueue: read the dead letter cursor of consumer group %s on connection %s: %w", g.id, c.name, err)
	}
	return lags, nil
}

// moveCursor 把死信消费组在死信 topic 的分区 partition 上的游标移到 next。
func (c *Connection) moveCursor(ctx context.Context, g *group, partition int, next int64) error {
	if err := c.conn.CommitOffset(ctx, g.deadGroup, g.deadTopic, partition, next); err != nil {
		return fmt.Errorf("mqueue: move the dead letter cursor of consumer group %s on %s partition %d to %d: %w",
			g.id, g.deadTopic, partition, next, err)
	}
	return nil
}

// eachPending 按分区、位置的顺序把被 f 选中的、待处理的死信一批一批交给 fn，fn 返回错误时停止。
// 每个分区最多处理开始时游标之后的条数，处理过程中新进来的死信不算。
func (c *Connection) eachPending(ctx context.Context, g *group, f DeadLetterFilter, fn func(partition int, recs []Record) error) error {
	if f.Limit < 0 {
		return fmt.Errorf("mqueue: dead letter limit must not be negative, got %d", f.Limit)
	}
	lags, err := c.cursor(ctx, g)
	if err != nil {
		return err
	}
	for _, p := range f.Partitions {
		if !slices.ContainsFunc(lags, func(l PartitionLag) bool { return l.Partition == p }) {
			return fmt.Errorf("mqueue: dead letter topic %s on connection %s has no partition %d, it has %d", g.deadTopic, c.name, p, len(lags))
		}
	}
	left := f.Limit // 还能选几条，f.Limit 为 0 时不限
	for _, l := range lags {
		if len(f.Partitions) > 0 && !slices.Contains(f.Partitions, l.Partition) {
			continue
		}
		n, from := l.Lag, max(l.Committed, 0)
		for n > 0 && (f.Limit == 0 || left > 0) {
			want := int(min(n, deadLetterBatch))
			if f.Limit > 0 {
				want = min(want, left)
			}
			recs, err := c.conn.Read(ctx, g.deadTopic, l.Partition, from, want)
			if err != nil {
				return fmt.Errorf("mqueue: read %s partition %d on connection %s: %w", g.deadTopic, l.Partition, c.name, err)
			}
			if len(recs) == 0 {
				break
			}
			if err := fn(l.Partition, recs); err != nil {
				return err
			}
			from = recs[len(recs)-1].Offset + 1
			n -= int64(len(recs))
			left -= len(recs)
		}
	}
	return nil
}

// addProgress 把分区 partition 上新处理的 count 条记进 progress，游标现在在 next。
func addProgress(progress []DeadLetterProgress, partition, count int, next int64) []DeadLetterProgress {
	if n := len(progress); n > 0 && progress[n-1].Partition == partition {
		progress[n-1].Count += count
		progress[n-1].Next = next
		return progress
	}
	return append(progress, DeadLetterProgress{Partition: partition, Count: count, Next: next})
}

// logProgress 记下重新处理、跳过了多少死信，用于事后追查。一条都没处理时不记：没有改变什么。
func (c *Connection) logProgress(ctx context.Context, msg string, progress []DeadLetterProgress) {
	total := 0
	for _, p := range progress {
		total += p.Count
	}
	if total == 0 {
		return
	}
	c.logger.LogAttrs(context.WithoutCancel(ctx), slog.LevelInfo, msg, slog.Int("count", total))
}

// decodeDeadLetter 把死信 topic 里的记录转成 DeadLetter。
func decodeDeadLetter(r Record) DeadLetter {
	dead, o := decodeRecord(r)
	msg := o.original(dead)
	msg.Attempt = o.attempts
	return DeadLetter{
		Topic:     r.Topic,
		Partition: r.Partition,
		Offset:    r.Offset,
		Time:      r.Time,
		Message:   msg,
		GroupID:   o.groupID,
		Attempts:  o.attempts,
		Error:     o.cause,
		Tenant:    o.tenant,
	}
}
