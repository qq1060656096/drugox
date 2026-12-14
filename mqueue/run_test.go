package mqueue_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
)

// discard 是不输出的 logger。
var discard = slog.New(slog.DiscardHandler)

// logEntry 是记下的一条日志：级别、文字和所有字段（包括 ctx 里用 mlog.WithAttrs 带的），字段的值转成字符串。
type logEntry struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// logRecorder 是记下所有日志的 slog.Handler。
type logRecorder struct {
	mu      *sync.Mutex
	entries *[]logEntry
	attrs   []slog.Attr
}

// newLogRecorder 返回一个 logRecorder 和用它的 logger。
func newLogRecorder() (*logRecorder, *slog.Logger) {
	r := &logRecorder{mu: new(sync.Mutex), entries: new([]logEntry)}
	return r, slog.New(r)
}

func (r *logRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *logRecorder) Handle(ctx context.Context, rec slog.Record) error {
	e := logEntry{level: rec.Level, msg: rec.Message, attrs: make(map[string]string)}
	add := func(a slog.Attr) { e.attrs[a.Key] = a.Value.Resolve().String() }
	for _, a := range r.attrs {
		add(a)
	}
	for _, a := range mlog.AttrsFromContext(ctx) {
		add(a)
	}
	rec.Attrs(func(a slog.Attr) bool {
		if a.Value.Kind() == slog.KindGroup { // mlog.Err 是 error 组：展开成 error.msg 这样的名字
			for _, g := range a.Value.Group() {
				e.attrs[a.Key+"."+g.Key] = g.Value.Resolve().String()
			}
			return true
		}
		add(a)
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.entries = append(*r.entries, e)
	return nil
}

func (r *logRecorder) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *r
	c.attrs = append(append([]slog.Attr(nil), r.attrs...), attrs...)
	return &c
}

func (r *logRecorder) WithGroup(string) slog.Handler { return r }

// find 返回文字是 msg 的所有日志。
func (r *logRecorder) find(msg string) []logEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []logEntry
	for _, e := range *r.entries {
		if e.msg == msg {
			out = append(out, e)
		}
	}
	return out
}

// runGroup 打开只有一个消费组 g 的连接 main（topic orders、死信 topic dlq），注册 h，在后台运行，
// 返回连接、生产者和停止运行的函数（停止时检查 Run 返回 nil）。
func runGroup(t *testing.T, logger *slog.Logger, g mqueue.ConsumerConfig, h mqueue.Handler) (*mqueue.Connection, *mqueue.Producer, string, func()) {
	t.Helper()
	store := t.Name() + "-" + time.Now().Format(time.RFC3339Nano)
	c := mqueuetest.MemoryConnection("main", store)
	c.Topics = []mqueue.TopicConfig{mqueuetest.Topic("orders", 1, time.Hour), mqueuetest.Topic("dlq", 1, time.Hour)}
	c.Producers = []mqueue.ProducerConfig{mqueuetest.Producer("p", nil)}
	c.Consumers = []mqueue.ConsumerConfig{g}
	m, err := mqueue.New(mqueue.Config{c}, mqueue.Env{}, mqueue.WithLogger(logger))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	conn := m.MustConnection("main")
	for _, name := range []string{"orders", "dlq"} {
		_, err := conn.CreateTopic(context.Background(), name)
		require.NoError(t, err)
	}
	conn.MustConsumer(g.GroupID, h)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				assert.NoError(t, err)
			case <-time.After(10 * time.Second):
				t.Error("Run did not return")
			}
		})
	}
	t.Cleanup(stop)
	return conn, conn.MustProducer("p"), store, stop
}

// waitFor 等 cond 成立，最多 10 秒。
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	require.Eventually(t, cond, 10*time.Second, 10*time.Millisecond)
}

func TestRunLogs(t *testing.T) {
	rec, logger := newLogRecorder()
	g := mqueuetest.DeadLetter(mqueuetest.Group("g", "orders"), "dlq")
	g.Attempts = mqueuetest.Ptr(2)
	var handlerAttrs atomic.Value
	c, p, _, stop := runGroup(t, logger, g, func(ctx context.Context, msg mqueue.TopicMessage) error {
		attrs := make(map[string]string)
		for _, a := range mlog.AttrsFromContext(ctx) {
			attrs[a.Key] = a.Value.String()
		}
		handlerAttrs.Store(attrs)
		return errors.New("boom")
	})
	_, err := p.Send(mtenant.WithID(context.Background(), "acme"), "orders", mqueue.Message{Key: "k", Value: []byte("v")})
	require.NoError(t, err)
	waitFor(t, func() bool { return len(rec.find("message moved to dead letter topic")) == 1 })
	stop()

	assert.Equal(t, map[string]string{
		"group_id": "g", "topic": "orders", "partition": "0", "offset": "0", mtenant.Key: "acme", "attempt": "2",
	}, handlerAttrs.Load(), "the handler's context carries the log fields")

	started := rec.find("consumer started")
	require.Len(t, started, 1)
	assert.Equal(t, slog.LevelInfo, started[0].level)
	assert.Equal(t, "main", started[0].attrs["connection"])
	assert.Equal(t, "g", started[0].attrs["group_id"])

	failed := rec.find("message handling failed")
	require.Len(t, failed, 2)
	assert.Equal(t, slog.LevelWarn, failed[0].level)
	assert.Equal(t, "1", failed[0].attrs["attempt"])
	assert.Equal(t, "2", failed[1].attrs["attempt"])
	assert.Equal(t, "boom", failed[0].attrs["error.msg"])

	moved := rec.find("message moved to dead letter topic")[0]
	assert.Equal(t, slog.LevelError, moved.level)
	for k, v := range map[string]string{
		"connection": "main", "group_id": "g", "topic": "orders", "partition": "0", "offset": "0", mtenant.Key: "acme",
		"dead_letter_topic": "dlq", "dead_letter_partition": "0", "dead_letter_offset": "0", "attempts": "2", "error.msg": "boom",
	} {
		assert.Equal(t, v, moved.attrs[k], k)
	}
	assert.Len(t, rec.find("consumer stopped"), 1)
	assert.Zero(t, lagOf(t, c, "g"))
}

func TestRunDropLogs(t *testing.T) {
	rec, logger := newLogRecorder()
	c, p, _, stop := runGroup(t, logger, mqueuetest.Group("g", "orders"), func(context.Context, mqueue.TopicMessage) error {
		return mqueue.Permanent(errors.New("bad format"))
	})
	_, err := p.Send(context.Background(), "orders", mqueue.Message{})
	require.NoError(t, err)
	waitFor(t, func() bool { return len(rec.find("message dropped")) == 1 })
	stop()
	dropped := rec.find("message dropped")[0]
	assert.Equal(t, slog.LevelError, dropped.level)
	assert.Equal(t, "1", dropped.attrs["attempts"])
	assert.Equal(t, "bad format", dropped.attrs["error.msg"])
	assert.Zero(t, lagOf(t, c, "g"))
}

func TestRunBackoff(t *testing.T) {
	g := mqueuetest.Group("g", "orders")
	g.Attempts = mqueuetest.Ptr(3)
	g.Backoff = mqueuetest.Ptr(50 * time.Millisecond)
	var mu sync.Mutex
	var at []time.Time
	_, p, _, stop := runGroup(t, discard, g, func(context.Context, mqueue.TopicMessage) error {
		mu.Lock()
		defer mu.Unlock()
		at = append(at, time.Now())
		return errors.New("boom")
	})
	_, err := p.Send(context.Background(), "orders", mqueue.Message{})
	require.NoError(t, err)
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(at) == 3 })
	stop()
	assert.GreaterOrEqual(t, at[1].Sub(at[0]), 50*time.Millisecond)
	assert.GreaterOrEqual(t, at[2].Sub(at[1]), 100*time.Millisecond, "the wait doubles")
}

func TestRunPanic(t *testing.T) {
	rec, logger := newLogRecorder()
	g := mqueuetest.DeadLetter(mqueuetest.Group("g", "orders"), "dlq")
	c, p, _, stop := runGroup(t, logger, g, func(context.Context, mqueue.TopicMessage) error { panic("nil map") })
	_, err := p.Send(context.Background(), "orders", mqueue.Message{})
	require.NoError(t, err)
	waitFor(t, func() bool { return len(rec.find("message moved to dead letter topic")) == 1 })
	stop()
	panicked := rec.find("handler panicked")
	require.Len(t, panicked, 1)
	assert.Equal(t, slog.LevelError, panicked[0].level)
	dead, err := c.DeadLetters(context.Background(), "g", mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, "mqueue: handler panicked: nil map", dead[0].Error)
}

func TestRunHandleTimeout(t *testing.T) {
	rec, logger := newLogRecorder()
	g := mqueuetest.Group("g", "orders")
	g.HandleTimeout = mqueuetest.Ptr(50 * time.Millisecond)
	results := make(chan error, 2)
	_, p, _, stop := runGroup(t, logger, g, func(ctx context.Context, msg mqueue.TopicMessage) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 50*time.Millisecond {
			results <- errors.New("no handle_timeout deadline")
			return nil
		}
		if string(msg.Value) == "slow" {
			time.Sleep(300 * time.Millisecond) // 不守截止时间
			results <- nil
			return nil
		}
		<-ctx.Done()
		results <- ctx.Err()
		return ctx.Err()
	})
	_, err := p.Send(context.Background(), "orders", mqueue.Message{Value: []byte("fast")}, mqueue.Message{Value: []byte("slow")})
	require.NoError(t, err)
	assert.ErrorIs(t, <-results, context.DeadlineExceeded)
	assert.NoError(t, <-results)
	stop()
	assert.Len(t, rec.find("handler still running after handle_timeout"), 1, "only the handler that overran is logged")
}

func TestRunStopDuringBackoff(t *testing.T) {
	g := mqueuetest.DeadLetter(mqueuetest.Group("g", "orders"), "dlq")
	g.Attempts = mqueuetest.Ptr(3)
	g.Backoff = mqueuetest.Ptr(time.Hour)
	called := make(chan struct{}, 1)
	c, p, _, stop := runGroup(t, discard, g, func(context.Context, mqueue.TopicMessage) error {
		called <- struct{}{}
		return errors.New("boom")
	})
	_, err := p.Send(context.Background(), "orders", mqueue.Message{})
	require.NoError(t, err)
	<-called
	stop()
	assert.EqualValues(t, 1, lagOf(t, c, "g"), "a message not done when stopping is not committed")
	pending, err := c.DeadLetterPending(context.Background(), "g")
	require.NoError(t, err)
	assert.Zero(t, pending[0].Pending, "nor written to the dead letter topic")
}

func TestRunRetriesDeadLetterWrites(t *testing.T) {
	rec, logger := newLogRecorder()
	g := mqueuetest.DeadLetter(mqueuetest.Group("g", "orders"), "dlq")
	c, p, store, stop := runGroup(t, logger, g, func(context.Context, mqueue.TopicMessage) error { return errors.New("boom") })
	mqueuetest.FailNext(store, mqueuetest.OpSendDeadLetter, 1, errors.New("not enough replicas"))
	_, err := p.Send(context.Background(), "orders", mqueue.Message{})
	require.NoError(t, err)
	waitFor(t, func() bool { return len(rec.find("message moved to dead letter topic")) == 1 })
	stop()
	retries := rec.find("write dead letter failed, retrying")
	require.Len(t, retries, 1)
	assert.Equal(t, "not enough replicas", retries[0].attrs["error.msg"])
	assert.Zero(t, lagOf(t, c, "g"))
}

func TestRunRetriesCommits(t *testing.T) {
	rec, logger := newLogRecorder()
	handled := make(chan struct{}, 10)
	c, p, store, stop := runGroup(t, logger, mqueuetest.Group("g", "orders"), func(context.Context, mqueue.TopicMessage) error {
		handled <- struct{}{}
		return nil
	})
	mqueuetest.FailNext(store, mqueuetest.OpCommit, 1, errors.New("coordinator not available"))
	_, err := p.Send(context.Background(), "orders", mqueue.Message{})
	require.NoError(t, err)
	<-handled
	waitFor(t, func() bool { return lagOf(t, c, "g") == 0 })
	stop()
	assert.Len(t, rec.find("commit failed"), 1)
}

func TestRunChecksTopics(t *testing.T) {
	store := t.Name() + "-" + time.Now().Format(time.RFC3339Nano)
	c := validConnection("main")
	c.Connection.Options = map[string]any{"store": store}
	m, err := mqueue.New(mqueue.Config{c}, mqueue.Env{}, mqueue.WithLogger(discard))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	conn := m.MustConnection("main")
	inv := conn.MustConsumer("order.inventory", noop)
	conn.MustConsumer("order.statistics", noop)
	_, err = conn.CreateTopic(context.Background(), "order.created")
	require.NoError(t, err)

	err = m.Run(context.Background(), inv)
	require.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	assert.EqualError(t, err, "mqueue: topic not found in the backend: topic order.inventory.dlq on connection main, create it with queue topic create")

	assert.ErrorIs(t, m.Run(context.Background(), nil), mqueue.ErrInvalidConsumer)

	mqueuetest.FailNext(store, mqueuetest.OpTopics, 1, errors.New("broker down"))
	assert.ErrorContains(t, m.Run(context.Background(), inv), "broker down")
}
