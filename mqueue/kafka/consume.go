package kafka

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/qq1060656096/drugox/mqueue"
)

// 一个分区读出来、还没交给 Claim.Next 的记录达到 pauseAt 条时暂停拉取这个分区，降到 resumeAt 条时恢复，
// 处理得慢或者在等重试的间隔时不会把整个分区读进内存。
const (
	pauseAt  = 100
	resumeAt = 50
)

// pollRecords 是一次 poll 最多取的记录数。
const pollRecords = 1000

// fetchMaxWait 是 broker 上没有新消息时，一次拉取请求最多等多久（fetch.max.wait.ms），franz-go 默认是 5 秒。
//
// 一个分区积压时会反复暂停、恢复拉取（见 pauseAt）。同一个 broker 上还有没有新消息的分区时，那时正有一个只带着空闲分区的
// 请求在等，恢复的分区要等它返回才能接着拉：这个等待就是每批（最多 pollRecords 条）之间的间隔。新消息一到 broker 就返回，
// 调短不影响收到消息的快慢，只是空闲时每秒多几个空请求。
const fetchMaxWait = 200 * time.Millisecond

// maxHeartbeatInterval 是消费组心跳间隔的上限，同 Kafka 客户端的默认值；session_timeout 短时取它的三分之一。
const maxHeartbeatInterval = 3 * time.Second

// Consume 实现 mqueue.Conn：以消费组 opts.GroupID 的一个成员订阅 opts.Topics，用 Kafka 自己的消费组协议
// （franz-go 默认的 cooperative-sticky 分配），位置就是 Kafka 的 offset，不自动提交。
//
// 打开 BlockRebalanceOnPoll：poll 到的记录分到各分区的 Claim 后才允许 rebalance，分区被收回时不会再把旧记录交给新的 Claim。
// 收回分区的回调里取消 fn 的 ctx 并等它返回，fn 返回前做的最后一次提交还在消费组里，提交得上；
// 等回调返回后分区才交给别的成员，最多等 opts.RebalanceTimeout，过了 broker 会把这个成员踢出消费组。
//
// broker 暂时不通时 franz-go 一直重连；broker 明确拒绝（没有权限、session_timeout 超出 broker 允许的范围）时返回错误。
func (c *conn) Consume(ctx context.Context, opts mqueue.ConsumeOptions, fn mqueue.ClaimFunc) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	g := &group{ctx: ctx, cancel: cancel, fn: fn, claims: make(map[topicPartition]*claim),
		logger: c.logger.With(slog.String("group_id", opts.GroupID))}
	reset := kgo.NewOffset().AtStart()
	if opts.AutoOffsetReset == mqueue.OffsetLatest {
		reset = kgo.NewOffset().AtEnd()
	}
	kopts := append(slices.Clone(c.base),
		kgo.ConsumerGroup(opts.GroupID),
		kgo.ConsumeTopics(opts.Topics...),
		kgo.ConsumeResetOffset(reset),
		kgo.DisableAutoCommit(),
		kgo.FetchMaxWait(fetchMaxWait),
		kgo.BlockRebalanceOnPoll(),
		kgo.OnPartitionsAssigned(g.assigned),
		kgo.OnPartitionsRevoked(g.revoked),
		kgo.OnPartitionsLost(g.revoked),
	)
	if opts.SessionTimeout > 0 {
		kopts = append(kopts,
			kgo.SessionTimeout(opts.SessionTimeout),
			kgo.HeartbeatInterval(min(maxHeartbeatInterval, opts.SessionTimeout/3)))
	}
	if opts.RebalanceTimeout > 0 {
		kopts = append(kopts, kgo.RebalanceTimeout(opts.RebalanceTimeout))
	}
	cl, err := kgo.NewClient(kopts...)
	if err != nil {
		return err
	}
	g.cl = cl

	for ctx.Err() == nil {
		fs := cl.PollRecords(ctx, pollRecords)
		if ctx.Err() != nil {
			break
		}
		if err := g.checkErrors(fs); err != nil {
			g.fail(err)
			break
		}
		fs.EachPartition(g.deliver)
		cl.AllowRebalance()
	}
	cl.AllowRebalance()
	// 先停掉所有 Claim（fn 返回前提交处理完的位置），再离开消费组
	g.stopAll()
	cl.Close()
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.err
}

// topicPartition 是一个分区。
type topicPartition struct {
	topic     string
	partition int32
}

// group 是一次 Consume 的状态：分到的分区和它们的 Claim。
type group struct {
	ctx    context.Context
	cancel context.CancelFunc // 停止消费
	fn     mqueue.ClaimFunc
	cl     *kgo.Client
	logger *slog.Logger

	mu      sync.Mutex
	claims  map[topicPartition]*claim
	stopped bool  // 正在停止，不再为新分到的分区启动 Claim
	err     error // 停止消费的错误，Consume 返回它
}

// fail 以 err 停止消费，只记第一个错误。
func (g *group) fail(err error) {
	g.mu.Lock()
	g.err = cmp.Or(g.err, err)
	g.mu.Unlock()
	g.cancel()
}

// checkErrors 处理 poll 返回的错误：再试也没用的（如没有权限、session_timeout 超出 broker 允许的范围）返回，停止消费；
// 别的记日志，franz-go 会自己重试。
func (g *group) checkErrors(fs kgo.Fetches) error {
	var fatal error
	fs.EachError(func(topic string, partition int32, err error) {
		var ke *kerr.Error
		if errors.As(err, &ke) && !ke.Retriable {
			fatal = cmp.Or(fatal, err)
			return
		}
		if errors.Is(err, context.Canceled) {
			return
		}
		g.logger.Warn("kafka fetch failed", slog.String("topic", topic), slog.Int("partition", int(partition)), slog.Any("error", err))
	})
	return fatal
}

// assigned 为新分到的分区各启动一个 Claim。
func (g *group) assigned(_ context.Context, _ *kgo.Client, tps map[string][]int32) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return
	}
	for topic, ps := range tps {
		for _, p := range ps {
			tp := topicPartition{topic, p}
			if _, ok := g.claims[tp]; ok {
				continue
			}
			c := newClaim(g, tp)
			g.claims[tp] = c
			go c.run()
		}
	}
}

// revoked 停掉被收回（或因为掉出消费组而丢失）的分区的 Claim，等 fn 返回后才返回。
func (g *group) revoked(_ context.Context, _ *kgo.Client, tps map[string][]int32) {
	var cs []*claim
	g.mu.Lock()
	for topic, ps := range tps {
		for _, p := range ps {
			tp := topicPartition{topic, p}
			if c, ok := g.claims[tp]; ok {
				delete(g.claims, tp)
				cs = append(cs, c)
			}
		}
	}
	g.mu.Unlock()
	stopClaims(cs)
}

// stopAll 停掉所有 Claim，之后分到的分区不再启动 Claim。
func (g *group) stopAll() {
	g.mu.Lock()
	g.stopped = true
	cs := make([]*claim, 0, len(g.claims))
	for tp, c := range g.claims {
		delete(g.claims, tp)
		cs = append(cs, c)
	}
	g.mu.Unlock()
	stopClaims(cs)
}

// stopClaims 取消 cs 的 ctx，等它们的 fn 都返回。
func stopClaims(cs []*claim) {
	for _, c := range cs {
		c.cancel()
	}
	for _, c := range cs {
		<-c.done
		c.close()
	}
}

// deliver 把 poll 到的一个分区的记录交给它的 Claim。
func (g *group) deliver(p kgo.FetchTopicPartition) {
	if len(p.Records) == 0 {
		return
	}
	g.mu.Lock()
	c := g.claims[topicPartition{p.Topic, p.Partition}]
	g.mu.Unlock()
	if c != nil {
		c.push(p.Records)
	}
}

// claim 是分到的一个分区，实现 mqueue.Claim。
type claim struct {
	g      *group
	tp     topicPartition
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // fn 返回后关闭
	wake   chan struct{} // 有新记录时通知 Next，容量 1

	mu     sync.Mutex
	buf    []*kgo.Record // 读出来还没交给 Next 的记录
	paused bool          // 是否暂停了拉取这个分区
	closed bool
}

// newClaim 创建分区 tp 的 Claim。
func newClaim(g *group, tp topicPartition) *claim {
	ctx, cancel := context.WithCancel(g.ctx)
	return &claim{g: g, tp: tp, ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1)}
}

// run 调用 fn 处理这个分区，fn 返回错误时停止整个 Consume。
func (c *claim) run() {
	defer close(c.done)
	if err := c.g.fn(c.ctx, c); err != nil {
		c.g.fail(err)
	}
}

// close 在 fn 返回后丢掉没处理的记录，恢复拉取：下次分到这个分区时从提交的位置重新读。
func (c *claim) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed, c.buf = true, nil
	if c.paused {
		c.paused = false
		c.g.cl.ResumeFetchPartitions(c.partitions())
	}
}

// push 追加 poll 到的记录，积压太多时暂停拉取这个分区。
func (c *claim) push(rs []*kgo.Record) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.buf = append(c.buf, rs...)
	if !c.paused && len(c.buf) >= pauseAt {
		c.paused = true
		c.g.cl.PauseFetchPartitions(c.partitions()) // 暂停时 franz-go 丢掉缓冲着的数据，恢复后从已经 poll 到的位置接着拉
	}
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// partitions 返回只有这个分区的 map，给暂停、恢复用。
func (c *claim) partitions() map[string][]int32 {
	return map[string][]int32{c.tp.topic: {c.tp.partition}}
}

// Topic 实现 mqueue.Claim。
func (c *claim) Topic() string { return c.tp.topic }

// Partition 实现 mqueue.Claim。
func (c *claim) Partition() int { return int(c.tp.partition) }

// Next 实现 mqueue.Claim：返回下一条记录，没有时等到有新记录或 ctx 结束。ctx 已经结束时不再返回缓冲着的记录。
func (c *claim) Next(ctx context.Context) (mqueue.Record, error) {
	for {
		if err := ctx.Err(); err != nil {
			return mqueue.Record{}, err
		}
		c.mu.Lock()
		if len(c.buf) > 0 {
			r := c.buf[0]
			c.buf[0] = nil
			c.buf = c.buf[1:]
			if c.paused && len(c.buf) <= resumeAt {
				c.paused = false
				c.g.cl.ResumeFetchPartitions(c.partitions())
			}
			c.mu.Unlock()
			return toRecord(r), nil
		}
		c.mu.Unlock()
		select {
		case <-c.wake:
		case <-ctx.Done():
		}
	}
}

// Commit 实现 mqueue.Claim：以消费组成员的身份同步提交 offset next。分区已经交给别的成员时 broker 会拒绝。
func (c *claim) Commit(ctx context.Context, next int64) error {
	var cerr error
	c.g.cl.CommitOffsetsSync(ctx, map[string]map[int32]kgo.EpochOffset{c.tp.topic: {c.tp.partition: {Epoch: -1, Offset: next}}},
		func(_ *kgo.Client, _ *kmsg.OffsetCommitRequest, resp *kmsg.OffsetCommitResponse, err error) {
			if err != nil {
				cerr = err
				return
			}
			for _, t := range resp.Topics {
				for _, p := range t.Partitions {
					cerr = cmp.Or(cerr, kerr.ErrorForCode(p.ErrorCode))
				}
			}
		})
	return cerr
}
