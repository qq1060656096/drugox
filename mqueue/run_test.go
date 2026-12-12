package mqueue

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlog"
)

// fakeDriver 是只在本包测试里用的驱动，用来模拟后端出错。
const fakeDriver = "fake"

func init() {
	Register(fakeDriver, func(cfg DriverConfig) (Conn, error) {
		c := &fakeConn{partitions: make(map[string]int)}
		for _, s := range cfg.Topics {
			c.partitions[s.Name] = s.Partitions
		}
		return c, nil
	})
}

// fakeConn 记录写入的记录，可以让前几次 Publish 失败，Consume 的行为由 consume 决定。
type fakeConn struct {
	partitions map[string]int // 配置里的 topic 都当作已经存在

	mu        sync.Mutex
	fails     int // 还要失败几次 Publish，负数表示一直失败
	published []Record
	consume   func(ctx context.Context, opts ConsumeOptions, fn ClaimFunc) error
}

func (c *fakeConn) Publish(_ context.Context, records []Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fails != 0 {
		c.fails--
		return errors.New("broker unavailable")
	}
	for i := range records {
		records[i].Position = strconv.Itoa(len(c.published) + i)
	}
	c.published = append(c.published, records...)
	return nil
}

func (c *fakeConn) Consume(ctx context.Context, opts ConsumeOptions, fn ClaimFunc) error {
	return c.consume(ctx, opts, fn)
}

func (c *fakeConn) Topics(_ context.Context, names []string) ([]TopicStatus, error) {
	out := make([]TopicStatus, len(names))
	for i, n := range names {
		p, ok := c.partitions[n]
		out[i] = TopicStatus{Name: n, Exists: ok, Partitions: p}
	}
	return out, nil
}

func (c *fakeConn) CreateTopics(context.Context, []TopicSpec) error { return nil }

func (c *fakeConn) Lag(context.Context, string, []string) ([]PartitionLag, error) { return nil, nil }

func (c *fakeConn) Read(context.Context, string, int, string, int) ([]Record, error) { return nil, nil }

func (c *fakeConn) CommitOffset(context.Context, string, string, int, string) error { return nil }

func (c *fakeConn) Close() error { return nil }

// records 返回写入的记录。
func (c *fakeConn) records() []Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Record(nil), c.published...)
}

// fakeClaim 是一个分区，Next 依次返回 records，之后返回 err；err 为 nil 时等到 ctx 结束。
type fakeClaim struct {
	records []Record
	err     error
}

func (c *fakeClaim) Topic() string  { return "orders" }
func (c *fakeClaim) Partition() int { return 0 }

func (c *fakeClaim) Next(ctx context.Context) (Record, error) {
	if len(c.records) > 0 {
		r := c.records[0]
		c.records = c.records[1:]
		return r, nil
	}
	if c.err != nil {
		return Record{}, c.err
	}
	<-ctx.Done()
	return Record{}, ctx.Err()
}

func (c *fakeClaim) Commit(context.Context, string) error { return nil }

// fakeManager 创建一个用 fake 驱动的 Manager：topic orders、retry、dlq，消费者 send_email 订阅 orders，
// 在 orders 上处理一次，dlq 为 true 时失败的消息进 dlq，否则丢弃。返回 Manager、它的连接和消费者 send_email 的 worker。
func fakeManager(t *testing.T, h Handler, dlq bool) (*Manager, *fakeConn, *worker) {
	t.Helper()
	return fakeManagerWithInterval(t, h, dlq, 0)
}

// fakeManagerWithInterval 和 fakeManager 相同，但可以指定提交间隔。
func fakeManagerWithInterval(t *testing.T, h Handler, dlq bool, interval time.Duration) (*Manager, *fakeConn, *worker) {
	t.Helper()
	keep := time.Duration(0)
	dead := ""
	if dlq {
		dead = "dlq"
	}
	one, zero := 1, time.Duration(0)
	start, timeout := StartEarliest, time.Second
	cfg := Config{
		Connections: map[string]ConnectionConfig{"default": {Driver: fakeDriver}},
		Topics: map[string]TopicConfig{
			"orders": {Connection: "default", Partitions: 2, Retention: &keep},
			"dlq":    {Connection: "default", Partitions: 1, Retention: &keep},
		},
		Consumers: map[string]ConsumerConfig{
			DefaultConsumer: {Start: &start, SessionTimeout: &timeout, HandleTimeout: &timeout, Attempts: &one, Backoff: &zero, CommitInterval: &interval},
			"send_email":    {DeadLetterTopic: &dead},
		},
	}
	m, err := New(cfg, Env{}, []Consumer{{Name: "send_email", Topics: []string{"orders"}, Handler: h}}, WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	return m, m.conns["default"].(*fakeConn), newWorker(m, m.consumers["send_email"])
}

// record 是 orders 上的一条记录。
func record() Record {
	return Record{Topic: "orders", Partition: 1, Position: "7", Key: "k", Value: []byte("v"), Time: time.Now()}
}

func TestBackoff(t *testing.T) {
	assert.Equal(t, time.Second, backoff(time.Second, 0, time.Hour))
	assert.Equal(t, 2*time.Second, backoff(time.Second, 1, time.Hour))
	assert.Equal(t, 8*time.Second, backoff(time.Second, 3, time.Hour))
	assert.Equal(t, time.Minute, backoff(time.Second, 6, time.Minute), "capped at the limit")
	assert.Equal(t, time.Minute, backoff(time.Second, 1000, time.Minute), "no overflow")
	assert.Equal(t, time.Minute, backoff(time.Hour, 0, time.Minute), "base above the limit")
	assert.Zero(t, backoff(0, 5, time.Minute))
}

func TestForwardRetriesUntilPublished(t *testing.T) {
	_, conn, w := fakeManager(t, func(context.Context, Message) error { return errors.New("boom") }, true)
	conn.fails = 1
	start := time.Now()
	assert.True(t, w.handle(t.Context(), -1, record()), "handled after the dead letter is written")
	assert.GreaterOrEqual(t, time.Since(start), forwardBackoff, "waits before writing again")

	recs := conn.records()
	require.Len(t, recs, 1)
	assert.Equal(t, "dlq", recs[0].Topic)
	assert.Equal(t, 0, recs[0].Partition)
	assert.Equal(t, "k", recs[0].Key)
}

func TestForwardStopsOnCancel(t *testing.T) {
	_, conn, w := fakeManager(t, func(context.Context, Message) error { return errors.New("boom") }, true)
	conn.fails = -1
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	assert.False(t, w.handle(ctx, -1, record()), "not handled, so not committed")
	assert.Empty(t, conn.records())
}

func TestHandlerPanic(t *testing.T) {
	_, conn, w := fakeManager(t, func(context.Context, Message) error { panic("oops") }, true)
	assert.True(t, w.handle(t.Context(), -1, record()))
	recs := conn.records()
	require.Len(t, recs, 1)
	var cause string
	for _, h := range recs[0].Headers {
		if h.Key == HeaderError {
			cause = string(h.Value)
		}
	}
	assert.Equal(t, "mqueue: handler panicked: oops", cause)
}

// TestHandlerLogAttrs 检查处理函数的 ctx 里的日志字段：消息带着租户 ID 时有 x-tenant-id，没有时不加。
func TestHandlerLogAttrs(t *testing.T) {
	tests := []struct {
		name    string
		headers []Header
		want    []slog.Attr
	}{
		{
			name:    "with tenant",
			headers: []Header{{Key: HeaderTenant, Value: []byte("shop_1")}},
			want:    []slog.Attr{slog.String("position", "7"), slog.String("x-tenant-id", "shop_1"), slog.Int("attempt", 1)},
		},
		{
			name: "without tenant",
			want: []slog.Attr{slog.String("position", "7"), slog.Int("attempt", 1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []slog.Attr
			_, _, w := fakeManager(t, func(ctx context.Context, _ Message) error {
				got = mlog.AttrsFromContext(ctx)
				return nil
			}, false)
			rec := record()
			rec.Headers = tt.headers
			assert.True(t, w.handle(t.Context(), -1, rec))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestHandleTimeout(t *testing.T) {
	var deadline time.Time
	_, _, w := fakeManager(t, func(ctx context.Context, _ Message) error {
		deadline, _ = ctx.Deadline()
		return nil
	}, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	// 处理前 ctx 已经结束：处理函数照样执行，它的 ctx 只有 handle_timeout 的截止时间
	assert.True(t, w.handle(ctx, -1, record()))
	assert.WithinDuration(t, start.Add(time.Second), deadline, 100*time.Millisecond)
}

func TestRunConsumeError(t *testing.T) {
	m, conn, _ := fakeManager(t, func(context.Context, Message) error { return nil }, false)
	conn.consume = func(ctx context.Context, _ ConsumeOptions, fn ClaimFunc) error {
		return fn(ctx, &fakeClaim{records: []Record{record()}, err: errors.New("connection reset")})
	}
	err := m.Run(t.Context())
	assert.EqualError(t, err, "mqueue: consumer send_email: read topic orders partition 0: connection reset")
}

func TestClaimStopsWithoutCommitWhenCanceled(t *testing.T) {
	_, conn, w := fakeManager(t, func(context.Context, Message) error { return errors.New("boom") }, true)
	conn.fails = -1
	ctx, cancel := context.WithCancel(t.Context())
	var committed []string
	c := &commitClaim{fakeClaim: fakeClaim{records: []Record{record()}}, commit: func(p string) error {
		committed = append(committed, p)
		return nil
	}}
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	assert.NoError(t, w.claim(ctx, c))
	assert.Empty(t, committed, "a message stuck in forwarding is not committed")
}

// TestRunRetriesPendingCommit 验证没有新消息时仍会重试失败的提交，且连续失败不会忙等。
func TestRunRetriesPendingCommit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		interval time.Duration
		minDelay time.Duration
	}{
		{"immediate", 0, time.Second},
		{"periodic", 5 * time.Second, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, conn, _ := fakeManagerWithInterval(t, func(context.Context, Message) error { return nil }, false, tc.interval)
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				rec := record()
				var attempts []time.Time
				c := &commitClaim{fakeClaim: fakeClaim{records: []Record{rec}}, commit: func(position string) error {
					assert.Equal(t, rec.Position, position, "retry the pending position")
					attempts = append(attempts, time.Now())
					if len(attempts) < 3 {
						return errors.New("commit unavailable")
					}
					assert.NoError(t, ctx.Err(), "retry succeeds before shutdown, not as a final commit")
					cancel()
					return nil
				}}
				conn.consume = func(ctx context.Context, _ ConsumeOptions, fn ClaimFunc) error { return fn(ctx, c) }
				require.NoError(t, m.Run(ctx))
				require.Len(t, attempts, 3, "retry while idle and do not recommit a successful position on stop")
				for i := 1; i < len(attempts); i++ {
					assert.GreaterOrEqual(t, attempts[i].Sub(attempts[i-1]), tc.minDelay, "wait between failed commits")
				}
			})
		})
	}
}

// TestRunFlushesLatestPositionDuringCommitBackoff 验证重试等待期间继续消费，停机时立即提交最新位置。
func TestRunFlushesLatestPositionDuringCommitBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		m, conn, _ := fakeManager(t, func(_ context.Context, msg Message) error {
			if msg.Position == "9" {
				stop()
			}
			return nil
		}, false)
		recs := []Record{record(), record(), record()}
		recs[1].Position, recs[2].Position = "8", "9"
		var positions []string
		c := &commitClaim{fakeClaim: fakeClaim{records: recs}, commit: func(p string) error {
			positions = append(positions, p)
			if len(positions) == 1 {
				return errors.New("commit unavailable")
			}
			return nil
		}}
		conn.consume = func(ctx context.Context, _ ConsumeOptions, fn ClaimFunc) error { return fn(ctx, c) }
		start := time.Now()
		require.NoError(t, m.Run(ctx))
		assert.Equal(t, []string{"7", "9"}, positions, "skip intermediate commits, flush the latest on stop")
		assert.Zero(t, time.Since(start), "do not wait for the retry timer during shutdown")
	})
}

// commitClaim 用回调记录提交位置或模拟提交失败。
type commitClaim struct {
	fakeClaim
	commit func(position string) error
}

func (c *commitClaim) Commit(_ context.Context, position string) error {
	return c.commit(position)
}
