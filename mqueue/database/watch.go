package database

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mlog"
)

// cleanupBatch 是删除过期消息时一条 DELETE 最多覆盖的 offset 范围，避免一次删太多长时间占着写锁。
const cleanupBatch = 1000

// watcher 发现分区有新写入时唤醒等待的 Claim.Next。本连接发送的消息写入后立即唤醒；别的进程、别的连接
// 发送的消息靠每 poll_interval 读一次 mqueue_partitions 的 next_offset 发现。有消费者在运行时才轮询，
// 轮询时顺便每分钟删除一次过期的消息。
type watcher struct {
	c *conn

	mu      sync.Mutex
	changed chan struct{}      // 有新写入时关闭，再换一个新的
	users   int                // 正在运行的 Consume 个数
	cancel  context.CancelFunc // 停止轮询，没有在轮询时为 nil
	done    chan struct{}      // 轮询结束时关闭
}

// newWatcher 创建 c 的 watcher，还不轮询。
func newWatcher(c *conn) *watcher {
	return &watcher{c: c, changed: make(chan struct{})}
}

// wait 返回一个通道，之后有新写入时关闭。
func (w *watcher) wait() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.changed
}

// notify 唤醒所有等待的人。
func (w *watcher) notify() {
	w.mu.Lock()
	defer w.mu.Unlock()
	close(w.changed)
	w.changed = make(chan struct{})
}

// start 在 Consume 开始时调用，第一个 Consume 开始轮询。
func (w *watcher) start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.users++
	if w.users == 1 {
		ctx, cancel := context.WithCancel(context.Background())
		w.cancel, w.done = cancel, make(chan struct{})
		go w.loop(ctx, w.done)
	}
}

// stop 在 Consume 返回时调用，最后一个 Consume 停止轮询并等它结束。
func (w *watcher) stop() {
	w.mu.Lock()
	w.users--
	if w.users > 0 {
		w.mu.Unlock()
		return
	}
	cancel, done := w.cancel, w.done
	w.cancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// close 在关闭连接时调用：还在轮询的话停掉并等它结束。正常情况下消费者都已经停了，这里什么都不用做。
func (w *watcher) close() {
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.cancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// loop 每 poll_interval 检查一次各分区的 next_offset，有变化就唤醒；每分钟删除一次过期的消息，开始时先删一次。
func (w *watcher) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	poll := time.NewTicker(w.c.pollInterval)
	defer poll.Stop()
	cleanup := time.NewTicker(w.c.cleanupInterval)
	defer cleanup.Stop()

	names := make([]string, len(w.c.topics))
	for i, t := range w.c.topics {
		names[i] = t.Name
	}
	marks := make(map[topicPartition]int64)
	failing := false // 上一次轮询失败了，只在失败、恢复时各记一次日志
	w.c.cleanup(ctx)
	for {
		changed, err := w.poll(ctx, names, marks)
		switch {
		case err != nil && ctx.Err() == nil && !failing:
			failing = true
			w.c.logger.LogAttrs(ctx, slog.LevelWarn, "poll partitions failed", mlog.Err(err))
		case err == nil && failing:
			failing = false
			w.c.logger.LogAttrs(ctx, slog.LevelInfo, "poll partitions recovered")
		}
		if changed {
			w.notify()
		}
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		case <-cleanup.C:
			w.c.cleanup(ctx)
		}
	}
}

// poll 读取 names 各分区的 next_offset，和上一次的 marks 比较，有变化时返回 true 并更新 marks。
func (w *watcher) poll(ctx context.Context, names []string, marks map[topicPartition]int64) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	rows, err := boundedQuery(ctx, w.c.timeout, func(ctx context.Context) (rows []partitionRow, err error) {
		err = w.c.db.WithContext(ctx).Raw("SELECT topic, part, next_offset FROM mqueue_partitions WHERE topic IN ?", names).Scan(&rows).Error
		return rows, err
	})
	if err != nil {
		return false, err
	}
	changed := false
	for _, r := range rows {
		tp := topicPartition{Topic: r.Topic, Part: r.Part}
		if old, ok := marks[tp]; !ok || old != r.NextOffset {
			marks[tp] = r.NextOffset
			changed = true
		}
	}
	return changed, nil
}

// cleanup 删除这个连接上声明的各 topic 里超过保留时间的消息，包括死信 topic 和没有人订阅的；retention 为 0 的不删。
// 分区数按库里实际的。多个进程同时删也没关系。
func (c *conn) cleanup(ctx context.Context) {
	var names []string
	for _, t := range c.topics {
		if t.Retention > 0 {
			names = append(names, t.Name)
		}
	}
	if len(names) == 0 {
		return
	}
	counts, err := boundedQuery(ctx, cleanupTimeout, func(ctx context.Context) (map[string]int, error) { return c.partitionCounts(ctx, names) })
	if err != nil {
		if ctx.Err() == nil {
			c.logger.LogAttrs(ctx, slog.LevelWarn, "delete expired messages failed", mlog.Err(err))
		}
		return
	}
	now := c.clock.now()
	for _, t := range c.topics {
		if t.Retention <= 0 {
			continue
		}
		cutoff := now.Add(-t.Retention).UnixNano()
		for p := range counts[t.Name] {
			tp := topicPartition{Topic: t.Name, Part: p}
			n, err := c.deleteExpired(ctx, tp, cutoff)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				c.logger.LogAttrs(ctx, slog.LevelWarn, "delete expired messages failed",
					slog.String("topic", tp.Topic), slog.Int("partition", tp.Part), mlog.Err(err))
				continue
			}
			if n > 0 {
				c.logger.LogAttrs(ctx, slog.LevelInfo, "expired messages deleted",
					slog.String("topic", tp.Topic), slog.Int("partition", tp.Part), slog.Int64("count", n))
			}
		}
	}
}

// deleteExpired 删除分区里时间早于 cutoff（Unix 纳秒）的消息：从还保留着的最早一条开始，按 offset 每 cleanupBatch 条一段，
// 删除段里过期的消息，碰到一段里一条都没过期时停止。消息按时间写入，过期的都在前面；和 Kafka 按段删除一样，
// 只从分区前面删。返回删除的条数。
func (c *conn) deleteExpired(ctx context.Context, tp topicPartition, cutoff int64) (int64, error) {
	var total int64
	for {
		n, err := boundedQuery(ctx, cleanupTimeout, func(ctx context.Context) (int64, error) {
			low, err := c.lowOffset(ctx, tp, -1)
			if err != nil || low < 0 {
				return 0, err
			}
			res := c.db.WithContext(ctx).Exec("DELETE FROM mqueue_records WHERE topic = ? AND part = ? AND msg_offset >= ? AND msg_offset < ? AND ts < ?",
				tp.Topic, tp.Part, low, low+cleanupBatch, cutoff)
			return res.RowsAffected, res.Error
		})
		total += n
		if err != nil || n == 0 {
			return total, err
		}
	}
}
