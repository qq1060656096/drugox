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
	// minCommitRetryInterval 是提交失败后的最短重试间隔，也用于逐条提交的消费者。
	minCommitRetryInterval = time.Second
	// maxBackoff 是原地重试、重试写入的最长间隔。
	maxBackoff = time.Hour
	// forwardBackoff 是转到重试 topic、死信 topic 失败后第一次重新写入前等待的时间，之后每次翻倍，最多 maxForwardBackoff。
	forwardBackoff    = time.Second
	maxForwardBackoff = time.Minute
)

// Run 运行 names 指定的消费者，names 为空时运行所有消费者，一直阻塞到 ctx 结束或出错。
// 开始前用 CheckTopics 检查它们读写的所有 topic，不满足时直接返回错误。
//
// 每个消费者以自己的名字作为消费组 ID 订阅它的 topic 和重试 topic，同一个分区里的消息串行处理。
// ctx 结束时停止读新消息，等正在处理的消息处理完（最多 handle_timeout）、提交进度、交出分区后返回 nil。
// 某个消费者出错时停止所有消费者，返回错误。
func (m *Manager) Run(ctx context.Context, names ...string) error {
	if len(names) == 0 {
		names = m.consumerNames
	}
	entries := make([]*consumerEntry, 0, len(names))
	var topics []string
	for _, name := range names {
		e, ok := m.consumers[name]
		if !ok {
			return fmt.Errorf("%w: %s", ErrConsumerNotFound, name)
		}
		entries = append(entries, e)
		topics = append(topics, e.topics()...)
	}
	if len(entries) == 0 {
		return nil
	}
	slices.Sort(topics)
	if err := m.CheckTopics(ctx, slices.Compact(topics)...); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make([]error, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		w := newWorker(m, e)
		wg.Go(func() {
			if err := w.run(ctx); err != nil {
				errs[i] = err
				cancel() // 一个消费者出错时停止所有消费者
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// worker 运行一个消费者。
type worker struct {
	m      *Manager
	e      *consumerEntry
	conn   Conn
	logger *slog.Logger
	tiers  map[string]int // 重试 topic → 第几档，从 0 开始
}

// newWorker 创建运行消费者 e 的 worker。
func newWorker(m *Manager, e *consumerEntry) *worker {
	w := &worker{m: m, e: e, conn: m.conns[e.conn], logger: m.logger, tiers: make(map[string]int, len(e.s.retry))}
	for i, r := range e.s.retry {
		w.tiers[r.Topic] = i
	}
	return w
}

// run 订阅消费者的 topic 和重试 topic，一直处理到 ctx 结束或出错。
func (w *worker) run(ctx context.Context) error {
	ctx = mlog.WithAttrs(ctx, slog.String("consumer", w.e.c.Name))
	w.logger.InfoContext(ctx, "consumer started")
	err := w.conn.Consume(ctx, ConsumeOptions{
		Group:          w.e.c.Name,
		Topics:         w.e.subscriptions(),
		Start:          w.e.s.start,
		SessionTimeout: w.e.s.sessionTimeout,
	}, w.claim)
	if err != nil {
		w.logger.LogAttrs(ctx, slog.LevelError, "consumer failed", mlog.Err(err))
		return fmt.Errorf("mqueue: consumer %s: %w", w.e.c.Name, err)
	}
	w.logger.InfoContext(ctx, "consumer stopped")
	return nil
}

// claim 串行处理分到的一个分区，直到 ctx 结束（分区被收回或停止消费）。处理完的位置按 commit_interval 提交，
// 返回前再提交一次。
func (w *worker) claim(ctx context.Context, c Claim) error {
	ctx = mlog.WithAttrs(ctx, slog.String("topic", c.Topic()), slog.Int("partition", c.Partition()))
	tier, ok := w.tiers[c.Topic()]
	if !ok {
		tier = -1
	}
	interval := w.e.s.commitInterval
	var pending string // 处理完但还没提交的位置
	nextCommit := time.Now().Add(interval)
	commit := func(ctx context.Context) {
		if pending == "" {
			return
		}
		if err := c.Commit(ctx, pending); err != nil {
			nextCommit = time.Now().Add(max(interval, minCommitRetryInterval))
			if ctx.Err() == nil { // ctx 结束导致的失败不用记，返回前的最后一次提交会再提交
				w.logger.LogAttrs(ctx, slog.LevelWarn, "commit failed", slog.String("position", pending), mlog.Err(err))
			}
			return
		}
		pending = ""
		nextCommit = time.Now().Add(interval)
	}
	defer func() { // 分区被收回或停止消费时 ctx 已经结束，换一个不会被取消的 ctx 做最后一次提交
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()
		commit(cctx)
	}()

	for {
		nextCtx, cancel := ctx, context.CancelFunc(func() {})
		timed := pending != "" // 没有新消息时也要按时提交，包括失败后的重试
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
		if !w.handle(ctx, tier, rec) {
			return nil // ctx 结束，这条记录没处理完，不提交，下次重新处理
		}
		pending = rec.Position
		if !time.Now().Before(nextCommit) {
			commit(ctx)
		}
	}
}

// handle 处理一条记录。tier 是记录所在的重试 topic 是第几档，-1 表示业务 topic。
// 处理完（成功、转到重试 topic 或死信、丢弃）返回 true；ctx 结束导致没处理完时返回 false，这条记录不能提交。
func (w *worker) handle(ctx context.Context, tier int, rec Record) bool {
	ctx = mlog.WithAttrs(ctx, slog.String("position", rec.Position))
	msg, o := decodeRecord(rec)
	if o.tenant != "" {
		// 和 HTTP 请求一样，日志带上租户 ID：处理函数记的日志和本包记的失败、转移日志都有
		ctx = mlog.WithAttrs(ctx, slog.String(mtenant.Key, o.tenant))
	}
	attempts := w.e.s.attempts
	if tier >= 0 {
		// 同一个重试 topic 里的消息延迟相同、按写入时间排列，等最前面的这条到期就行
		if !sleepUntil(ctx, rec.Time.Add(w.e.s.retry[tier].Delay)) {
			return false
		}
		attempts = 1 // 重试 topic 里每一档只处理一次
	}
	var err error
	made := 0
	for i := range attempts {
		made++
		msg.Attempt = o.attempts + made
		if err = w.call(ctx, msg, o.tenant); err == nil {
			return true
		}
		w.logger.LogAttrs(ctx, slog.LevelWarn, "message handling failed", slog.Int("attempt", msg.Attempt), mlog.Err(err))
		if IsPermanent(err) {
			break
		}
		if i < attempts-1 && !sleep(ctx, backoff(w.e.s.backoff, i, maxBackoff)) {
			return false
		}
	}
	return w.giveUp(ctx, tier, msg, o, o.attempts+made, err)
}

// call 调用处理函数：ctx 不随停止消费而取消，带 handle_timeout 的截止时间和租户 ID；处理函数 panic 时恢复并当作失败。
func (w *worker) call(ctx context.Context, msg Message, tenantID string) (err error) {
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), w.e.s.handleTimeout)
	defer cancel()
	if tenantID != "" {
		hctx = mtenant.WithID(hctx, tenantID)
	}
	hctx = mlog.WithAttrs(hctx, slog.Int("attempt", msg.Attempt))
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("mqueue: handler panicked: %v", v)
			w.logger.LogAttrs(hctx, slog.LevelError, "handler panicked", mlog.Recovered(v)) // 在 recover 所在的 defer 里取调用栈
		}
	}()
	return w.e.c.Handler(hctx, msg)
}

// giveUp 在原地处理都失败后决定消息的去处：还有下一档重试就转到重试 topic，否则转进死信，没有死信就丢弃。
// cause 是 Permanent 包装的错误时跳过剩下的重试。返回值同 handle。
func (w *worker) giveUp(ctx context.Context, tier int, msg Message, o origin, attempts int, cause error) bool {
	if next := tier + 1; !IsPermanent(cause) && next < len(w.e.s.retry) {
		r := w.e.s.retry[next]
		rec, ok := w.forward(ctx, r.Topic, msg, o, attempts, "", nil)
		if !ok {
			return false
		}
		w.logger.LogAttrs(ctx, slog.LevelWarn, "message moved to retry topic",
			slog.String("retry_topic", r.Topic), slog.Int("retry_partition", rec.Partition), slog.String("retry_position", rec.Position),
			slog.Duration("delay", r.Delay), slog.Int("attempts", attempts))
		return true
	}
	if dlq := w.e.s.deadLetterTopic; dlq != "" {
		rec, ok := w.forward(ctx, dlq, msg, o, attempts, w.e.c.Name, cause)
		if !ok {
			return false
		}
		w.logger.LogAttrs(ctx, slog.LevelError, "message moved to dead letter topic",
			slog.String("dead_letter_topic", dlq), slog.Int("dead_letter_partition", rec.Partition), slog.String("dead_letter_position", rec.Position),
			slog.Int("attempts", attempts), mlog.Err(cause))
		return true
	}
	w.logger.LogAttrs(ctx, slog.LevelError, "message dropped", slog.Int("attempts", attempts), mlog.Err(cause))
	return true
}

// forward 把 msg 写到重试 topic 或死信 topic（consumer 不为空时是死信），写入失败时按退避一直重试，
// 写进去之前原消息不能提交。写入成功时返回写入的记录（带着位置）和 true，ctx 结束时返回 false。
// 记录的时间戳用写入的时间，Kafka 按它判断过期、重试按它计算到期时间；原消息的时间在 header 里。
func (w *worker) forward(ctx context.Context, topic string, msg Message, o origin, attempts int, consumer string, cause error) (Record, bool) {
	t := w.m.topics[topic]
	rec := Record{
		Topic:     topic,
		Partition: t.partition(msg.Key),
		Key:       msg.Key,
		Value:     msg.Value,
		Headers:   forwardHeaders(msg, o, attempts, consumer, cause),
		Time:      time.Now(),
	}
	for i := 0; ; i++ {
		recs := []Record{rec}
		err := w.conn.Publish(ctx, recs)
		if err == nil {
			return recs[0], true
		}
		if ctx.Err() != nil {
			return Record{}, false
		}
		w.logger.LogAttrs(ctx, slog.LevelError, "forward message failed, retrying", slog.String("to_topic", topic), mlog.Err(err))
		if !sleep(ctx, backoff(forwardBackoff, i, maxForwardBackoff)) {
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

// sleepUntil 等到 t，ctx 先结束时返回 false。
func sleepUntil(ctx context.Context, t time.Time) bool {
	return sleep(ctx, time.Until(t))
}
