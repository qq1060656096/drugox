package mqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mtenant"
)

const (
	// commitTimeout 是停止处理一个分区时最后一次提交的超时时间。
	commitTimeout = 10 * time.Second
	// minCommitRetryInterval 是提交失败后的最短重试间隔。
	minCommitRetryInterval = time.Second
	// deadLetterBackoff 是写死信失败后第一次重新写入前等待的时间，之后每次翻倍，最多 maxDeadLetterBackoff。
	deadLetterBackoff    = time.Second
	maxDeadLetterBackoff = time.Minute
	// deadLetterSendTimeout 是写一次死信最多等多久，过了算这一次失败，接着重试。
	deadLetterSendTimeout = time.Minute
	// minRebalanceTimeout、rebalanceSlack 决定分区重新分配时等一个消费者交出分区的最长时间：
	// 取 minRebalanceTimeout 和 handle_timeout 加 rebalanceSlack 两者中较大的，处理时间接近 handle_timeout 的消息不会让消费者被踢出消费组。
	minRebalanceTimeout = time.Minute
	rebalanceSlack      = 10 * time.Second
	// overrunGrace 是处理函数过了 handle_timeout 之后再等多久才记 handler still running 的日志：
	// 守截止时间的处理函数在 ctx 到期后马上返回，不该被记成超时未返回。
	overrunGrace = 100 * time.Millisecond
)

// Run 运行 consumers，不给时运行所有注册了的消费者，一直阻塞到 ctx 结束或出错。每运行一次，这些消费组里各多一个成员。
//
// 开始前检查它们订阅的 topic 和死信 topic 在后端里都存在，缺一个就返回 ErrTopicNotFound，一个消费者都不运行；
// 连不上后端也在这里返回错误。之后每个分区里的消息按位置的顺序一条一条处理，不同的分区同时处理；
// 处理完的位置按 auto_commit_interval 提交。
//
// ctx 结束时不再取新消息，正在处理的那条等处理函数返回：成功的提交后退出；失败的不重试、不进死信、不提交，
// 下次从头再处理。然后离开消费组，返回 nil。后端暂时不通时消费者一直重连，不返回；
// 后端明确拒绝（如没有权限）时停掉所有消费者，返回错误。运行中订阅的 topic 被删时，Kafka 上消费者照旧运行，
// 等 topic 重新建出来，和 Kafka 的 Java 客户端一样。
func (m *Manager) Run(ctx context.Context, consumers ...*Consumer) error {
	if len(consumers) == 0 {
		consumers = m.Consumers()
	}
	var unique []*Consumer
	for _, c := range consumers {
		if c == nil {
			return fmt.Errorf("%w: nil consumer", ErrInvalidConsumer)
		}
		if !slices.Contains(unique, c) {
			unique = append(unique, c)
		}
	}
	if len(unique) == 0 {
		return nil
	}
	topics := make(map[*Connection][]string)
	var conns []*Connection
	for _, c := range unique {
		if _, ok := topics[c.conn]; !ok {
			conns = append(conns, c.conn)
		}
		topics[c.conn] = append(topics[c.conn], c.g.readsAndWrites()...)
	}
	var errs []error
	for _, conn := range conns {
		if err := conn.requireTopics(ctx, topics[conn]); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs = make([]error, len(unique))
	var wg sync.WaitGroup
	for i, c := range unique {
		w := &worker{c: c, logger: c.conn.logger}
		wg.Go(func() {
			if err := w.run(ctx); err != nil {
				errs[i] = err
				cancel() // 一个消费者出错时停掉所有消费者：不留下只有部分消费组在跑的进程
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// worker 运行一个消费者。
type worker struct {
	c      *Consumer
	logger *slog.Logger
}

// run 以消费组的一个成员订阅它的 topic，一直处理到 ctx 结束或出错。
func (w *worker) run(ctx context.Context) error {
	g := w.c.g
	ctx = mlog.WithAttrs(ctx, slog.String("group_id", g.id))
	w.logger.LogAttrs(ctx, slog.LevelInfo, "consumer started", slog.Any("topics", g.topics))
	err := w.c.conn.conn.Consume(ctx, ConsumeOptions{
		GroupID:          g.id,
		Topics:           slices.Clone(g.topics),
		AutoOffsetReset:  g.reset,
		SessionTimeout:   g.sessionTimeout,
		RebalanceTimeout: max(minRebalanceTimeout, g.handleTimeout+rebalanceSlack),
	}, w.claim)
	if err != nil {
		w.logger.LogAttrs(ctx, slog.LevelError, "consumer failed", slog.Any("topics", g.topics), mlog.Err(err))
		return fmt.Errorf("mqueue: consumer group %s on connection %s: %w", g.id, w.c.conn.name, err)
	}
	w.logger.LogAttrs(ctx, slog.LevelInfo, "consumer stopped", slog.Any("topics", g.topics))
	return nil
}

// claim 串行处理分到的一个分区，直到 ctx 结束（分区被收回或停止消费）。处理完的位置按 auto_commit_interval 提交，
// 返回前再提交一次。
func (w *worker) claim(ctx context.Context, c Claim) error {
	ctx = mlog.WithAttrs(ctx, slog.String("topic", c.Topic()), slog.Int("partition", c.Partition()))
	interval := w.c.g.commitInterval
	pending := int64(-1) // 处理完但还没提交的位置，-1 表示没有
	nextCommit := time.Now().Add(interval)
	commit := func(ctx context.Context) {
		if pending < 0 {
			return
		}
		if err := c.Commit(ctx, pending+1); err != nil {
			nextCommit = time.Now().Add(max(interval, minCommitRetryInterval))
			if ctx.Err() == nil { // ctx 结束导致的失败不用记，返回前的最后一次提交会再提交
				w.logger.LogAttrs(ctx, slog.LevelWarn, "commit failed", slog.Int64("offset", pending+1), mlog.Err(err))
			}
			return
		}
		pending = -1
		nextCommit = time.Now().Add(interval)
	}
	defer func() { // 分区被收回或停止消费时 ctx 已经结束，换一个不会被取消的 ctx 做最后一次提交
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()
		commit(cctx)
	}()

	for {
		nextCtx, cancel := ctx, context.CancelFunc(func() {})
		timed := pending >= 0 // 没有新消息时也要按时提交，包括失败后的重试
		if timed {
			nextCtx, cancel = context.WithDeadline(ctx, nextCommit)
		}
		rec, err := c.Next(nextCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if timed && errors.Is(err, context.DeadlineExceeded) {
				commit(ctx)
				continue
			}
			return fmt.Errorf("read topic %s partition %d: %w", c.Topic(), c.Partition(), err)
		}
		if !w.handle(ctx, rec) {
			return nil // ctx 结束，这条记录没处理完，不提交，下次从头再处理
		}
		pending = rec.Offset
		if !time.Now().Before(nextCommit) {
			commit(ctx)
		}
	}
}

// handle 处理一条记录：连第一次在内一共处理 attempts 次，间隔从 backoff 起每次翻倍；都失败或处理函数返回 Permanent
// 后按 on_exhausted 进死信或丢弃。处理完（成功、已经进了死信、已经丢弃）返回 true；
// ctx 结束导致没处理完时返回 false，这条记录不能提交。
func (w *worker) handle(ctx context.Context, rec Record) bool {
	g := w.c.g
	msg, o := decodeRecord(rec)
	ctx = messageContext(ctx, msg, o.tenant)
	var err error
	made := 0
	for i := range g.attempts {
		made++
		msg.Attempt = made
		if err = w.c.call(ctx, msg, o.tenant); err == nil {
			return true
		}
		w.logger.LogAttrs(ctx, slog.LevelWarn, "message handling failed", slog.Int("attempt", made), mlog.Err(err))
		if ctx.Err() != nil {
			return false // 正在停止：失败的不重试、不进死信、不提交
		}
		if IsPermanent(err) {
			break
		}
		if i < g.attempts-1 && !sleep(ctx, backoff(g.backoff, i, maxBackoff)) {
			return false
		}
	}
	ctx = mlog.WithAttrs(ctx, slog.Int("attempt", made))
	if g.onExhausted == ExhaustedDrop {
		w.logger.LogAttrs(ctx, slog.LevelError, "message dropped", slog.Int("attempts", made), mlog.Err(err))
		return true
	}
	dead, ok := w.writeDeadLetter(ctx, msg, o.tenant, made, err)
	if !ok {
		return false
	}
	w.logger.LogAttrs(ctx, slog.LevelError, "message moved to dead letter topic",
		slog.String("dead_letter_topic", dead.Topic), slog.Int("dead_letter_partition", dead.Partition),
		slog.Int64("dead_letter_offset", dead.Offset), slog.Int("attempts", made), mlog.Err(err))
	return true
}

// messageContext 给 ctx 加上和一条消息有关的日志字段：offset，消息带着租户时还有 x-tenant-id。
// group_id、topic、partition 已经在 ctx 里，attempt 由 call 加。
func messageContext(ctx context.Context, msg TopicMessage, tenant string) context.Context {
	ctx = mlog.WithAttrs(ctx, slog.Int64("offset", msg.Offset))
	if tenant != "" {
		// 和 HTTP 请求一样，日志带上租户 ID：处理函数记的日志和本包记的失败、死信日志都有
		ctx = mlog.WithAttrs(ctx, slog.String(mtenant.Key, tenant))
	}
	return ctx
}

// call 调用处理函数：ctx 不随停止消费而取消，带 handle_timeout 的截止时间、租户 ID 和日志字段；
// 处理函数 panic 时恢复并当作失败；过了 handle_timeout 还没返回时记一条 error 日志，之后照旧等它返回。
func (c *Consumer) call(ctx context.Context, msg TopicMessage, tenant string) (err error) {
	timeout := c.g.handleTimeout
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if tenant != "" {
		hctx = mtenant.WithID(hctx, tenant)
	}
	hctx = mlog.WithAttrs(hctx, slog.Int("attempt", msg.Attempt))
	logger := c.conn.logger
	overrun := time.AfterFunc(timeout+overrunGrace, func() {
		logger.LogAttrs(hctx, slog.LevelError, "handler still running after handle_timeout", slog.Duration("handle_timeout", timeout))
	})
	defer overrun.Stop()
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("mqueue: handler panicked: %v", v)
			logger.LogAttrs(hctx, slog.LevelError, "handler panicked", mlog.Recovered(v)) // 在 recover 所在的 defer 里取调用栈
		}
	}()
	return c.handler(hctx, msg)
}

// writeDeadLetter 把 msg 写进消费组的死信 topic，写入失败时按退避一直重试，写进去之前原消息不能提交，分区停在这条上。
// 写入成功时返回写入的记录（带着它在死信 topic 上的分区和位置）和 true，ctx 结束时返回 false。
func (w *worker) writeDeadLetter(ctx context.Context, msg TopicMessage, tenant string, attempts int, cause error) (Record, bool) {
	g := w.c.g
	rec := Record{
		Topic:   g.deadTopic,
		Key:     msg.Key,
		Value:   msg.Value,
		Headers: deadLetterHeaders(msg, tenant, g.id, attempts, cause),
	}
	for i := 0; ; i++ {
		recs := []Record{rec}
		sctx, cancel := context.WithTimeout(ctx, deadLetterSendTimeout)
		err := w.c.conn.conn.SendDeadLetter(sctx, recs)
		cancel()
		if err == nil {
			return recs[0], true
		}
		if ctx.Err() != nil {
			return Record{}, false
		}
		w.logger.LogAttrs(ctx, slog.LevelError, "write dead letter failed, retrying", slog.String("dead_letter_topic", g.deadTopic), mlog.Err(err))
		if !sleep(ctx, backoff(deadLetterBackoff, i, maxDeadLetterBackoff)) {
			return Record{}, false
		}
	}
}

// backoff 返回第 i 次（从 0 开始）重试前等待的时间：base 每次翻倍，最多 limit。
func backoff(base time.Duration, i int, limit time.Duration) time.Duration {
	d := base
	for range i {
		if d >= limit/2 {
			return limit
		}
		d *= 2
	}
	return min(d, limit)
}

// sleep 等待 d，ctx 先结束时返回 false。
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
