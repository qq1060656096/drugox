// Package mqueuetest 是 mqueue 各驱动共用的一致性测试，以及只给测试用的进程内驱动 memory（见 MemoryDriver）。
//
// 同一套用例验证契约：按 key 分区且同一个 key 有序、不同消费组各收一份全量、同一个消费组分摊分区、
// 停止后从提交的位置继续、按 commit_interval 提交、新消费组从 earliest 或 latest 开始、停止时等正在处理的消息处理完、
// 原地重试后转到重试 topic 再转进死信、Permanent 直接进死信、没有死信时丢弃、租户 ID 随消息传递、启动时校验 topic、
// 不加入消费组按位置读和设置提交位置、查看跳过重新处理死信。
// 各驱动的测试提供一个 Backend 后调用 Run：
//
//	func TestConformance(t *testing.T) {
//		mqueuetest.Run(t, mqueuetest.Backend{
//			Driver:  "database",
//			Options: func(t *testing.T) map[string]any { return map[string]any{"group": "queue", "conn": "default"} },
//			Env:     func(t *testing.T) mqueue.Env { return mqueue.Env{DB: newTestDB(t)} },
//		})
//	}
//
// 每个用例用随机前缀命名 topic 和消费者，用 Manager.CreateTopics 建 topic，多个用例可以共用一个后端。
package mqueuetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
)

// Backend 描述一个要验证的后端。
type Backend struct {
	// Driver 是驱动名。
	Driver string
	// Options 返回连接的驱动参数，每个用例调用一次。同一个用例里用这份参数创建的多个连接要读写同一份数据。
	Options func(t *testing.T) map[string]any
	// Env 返回驱动用到的共享资源，为 nil 时用零值。
	Env func(t *testing.T) mqueue.Env
	// Timeout 是等待消息到达的最长时间，0 表示 10 秒。Kafka 的消费组 rebalance 比较慢，可以设长一些。
	Timeout time.Duration
}

// Run 在 b 上并行执行全部用例。
func Run(t *testing.T, b Backend) {
	t.Helper()
	cases := []struct {
		name string
		fn   func(t *testing.T, f *fixture)
	}{
		{"PublishConsume", testPublishConsume},
		{"ConsumerGroups", testConsumerGroups},
		{"SameGroup", testSameGroup},
		{"ResumeFromCommit", testResumeFromCommit},
		{"CommitInterval", testCommitInterval},
		{"StartLatest", testStartLatest},
		{"GracefulStop", testGracefulStop},
		{"RetryThenDeadLetter", testRetryThenDeadLetter},
		{"Permanent", testPermanent},
		{"DropWithoutDeadLetter", testDrop},
		{"Tenant", testTenant},
		{"CheckTopics", testCheckTopics},
		{"ReadAndCommitOffset", testReadAndCommitOffset},
		{"DeadLetters", testDeadLetters},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.fn(t, newFixture(t, b))
		})
	}
}

// fixture 是一个用例用到的后端参数和命名前缀。
type fixture struct {
	t       *testing.T
	b       Backend
	opts    map[string]any
	env     mqueue.Env
	prefix  string // topic 名、消费者名的前缀
	timeout time.Duration
}

// newFixture 为一个用例准备后端参数和随机前缀。
func newFixture(t *testing.T, b Backend) *fixture {
	f := &fixture{t: t, b: b, opts: b.Options(t), prefix: "t" + randomHex(t, 4), timeout: b.Timeout}
	if b.Env != nil {
		f.env = b.Env(t)
	}
	if f.timeout == 0 {
		f.timeout = 10 * time.Second
	}
	return f
}

// name 返回加上用例前缀的名字。
func (f *fixture) name(s string) string { return f.prefix + "_" + s }

// config 返回一份配置：topics 是不带前缀的 topic 名 → 分区数，都在 default 连接上；
// consumers 是不带前缀的消费者名 → 消费者配置，其中的 topic 名要已经带上前缀；default 用 defaultConsumer。
func (f *fixture) config(topics map[string]int, consumers map[string]mqueue.ConsumerConfig) mqueue.Config {
	cfg := mqueue.Config{
		Connections: map[string]mqueue.ConnectionConfig{"default": {Driver: f.b.Driver, Options: f.opts}},
		Topics:      make(map[string]mqueue.TopicConfig, len(topics)),
		Consumers:   map[string]mqueue.ConsumerConfig{mqueue.DefaultConsumer: defaultConsumer()},
	}
	for name, p := range topics {
		cfg.Topics[f.name(name)] = mqueue.TopicConfig{Connection: "default", Partitions: p, Retention: ptr(time.Duration(0))}
	}
	for name, cc := range consumers {
		cfg.Consumers[f.name(name)] = cc
	}
	return cfg
}

// defaultConsumer 是测试用的消费者默认配置：从头读、只处理一次、每条立即提交。
func defaultConsumer() mqueue.ConsumerConfig {
	return mqueue.ConsumerConfig{
		Start:          ptr(mqueue.StartEarliest),
		SessionTimeout: ptr(10 * time.Second),
		HandleTimeout:  ptr(5 * time.Second),
		Attempts:       ptr(1),
		Backoff:        ptr(10 * time.Millisecond),
		CommitInterval: ptr(time.Duration(0)),
	}
}

// manager 创建 Manager，测试结束时关闭。
func (f *fixture) manager(cfg mqueue.Config, consumers ...mqueue.Consumer) *mqueue.Manager {
	f.t.Helper()
	m, err := mqueue.New(cfg, f.env, consumers, mqueue.WithLogger(slog.New(slog.NewTextHandler(testWriter{f.t}, nil))))
	require.NoError(f.t, err, "new manager")
	f.t.Cleanup(func() { assert.NoError(f.t, m.Close(), "close manager") })
	return m
}

// createTopics 建出配置里的所有 topic。
func (f *fixture) createTopics(m *mqueue.Manager) {
	f.t.Helper()
	require.NoError(f.t, m.CreateTopics(f.t.Context()), "create topics")
}

// run 在后台运行 m 的消费者，返回停止函数：取消 Run 的 ctx 并等它返回，返回 Run 的错误，多次调用返回同一个结果。
// 测试结束时自动停止（在关闭 Manager 之前）。
func (f *fixture) run(m *mqueue.Manager, names ...string) (stop func() error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx, names...) }()
	var once sync.Once
	var err error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case err = <-done:
			case <-time.After(f.timeout + 30*time.Second):
				err = errors.New("run did not return after cancel")
			}
		})
		return err
	}
	f.t.Cleanup(func() { assert.NoError(f.t, stop(), "stop run") })
	return stop
}

// readOne 用连接 default 以一个新消费组从头读 topic，返回读到的第一条记录。
func (f *fixture) readOne(m *mqueue.Manager, topic string) mqueue.Record {
	f.t.Helper()
	return f.readFirst(m, topic, f.name("reader_"+randomHex(f.t, 2)))
}

// readFirst 用连接 default 以消费组 group 读 topic，返回读到的第一条记录。
func (f *fixture) readFirst(m *mqueue.Manager, topic, group string) mqueue.Record {
	f.t.Helper()
	conn, err := m.Conn("default")
	require.NoError(f.t, err)
	ctx, cancel := context.WithTimeout(f.t.Context(), f.timeout)
	defer cancel()
	got := make(chan mqueue.Record, 1)
	done := make(chan error, 1)
	go func() {
		done <- conn.Consume(ctx, mqueue.ConsumeOptions{
			Group:          group,
			Topics:         []string{topic},
			Start:          mqueue.StartEarliest,
			SessionTimeout: 10 * time.Second,
		}, func(ctx context.Context, c mqueue.Claim) error {
			r, err := c.Next(ctx)
			if err == nil {
				select {
				case got <- r:
				default:
				}
			}
			<-ctx.Done()
			return nil
		})
	}()
	var r mqueue.Record
	select {
	case r = <-got:
	case <-ctx.Done():
		f.t.Fatalf("no record in topic %s", topic)
	}
	cancel()
	require.NoError(f.t, <-done, "consume %s", topic)
	return r
}

// received 是处理函数收到的一条消息和当时的上下文信息。
type received struct {
	msg      mqueue.Message
	tenant   string    // ctx 里的租户 ID
	deadline bool      // ctx 是否有截止时间
	at       time.Time // 收到的时间
}

// collector 记录处理函数收到的消息。
type collector struct {
	mu   sync.Mutex
	msgs []received
}

// handler 返回处理函数：先记下收到的消息，再调用 fn 决定返回值，fn 为 nil 时返回 nil。
func (c *collector) handler(fn func(ctx context.Context, msg mqueue.Message) error) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.Message) error {
		r := received{msg: msg, at: time.Now()}
		r.tenant, _ = mtenant.IDFromContext(ctx)
		_, r.deadline = ctx.Deadline()
		c.mu.Lock()
		c.msgs = append(c.msgs, r)
		c.mu.Unlock()
		if fn == nil {
			return nil
		}
		return fn(ctx, msg)
	}
}

// all 返回到目前为止收到的消息。
func (c *collector) all() []received {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.msgs)
}

// values 返回到目前为止收到的消息的 Value。
func (c *collector) values() []string {
	var vs []string
	for _, r := range c.all() {
		vs = append(vs, string(r.msg.Value))
	}
	return vs
}

// waitN 等到收到至少 n 条消息，超时时测试失败。
func (c *collector) waitN(t *testing.T, n int, timeout time.Duration) []received {
	t.Helper()
	waitFor(t, timeout, fmt.Sprintf("receive %d messages", n), func() bool { return len(c.all()) >= n })
	return c.all()
}

// waitFor 每隔 20ms 检查一次 cond，直到返回 true；超过 timeout 时测试失败，what 说明在等什么。
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting to %s", timeout, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// testPublishConsume 验证消息原样到达、同一个 key 在同一个分区且有序、没有 key 的消息轮流写到各分区、处理函数的 ctx 有截止时间，
// 以及发送时返回的分区、位置、时间和处理时收到的一致。
func testPublishConsume(t *testing.T, f *fixture) {
	orders := f.name("orders")
	var col collector
	m := f.manager(f.config(map[string]int{"orders": 3}, map[string]mqueue.ConsumerConfig{"c": {DeadLetterTopic: ptr("")}}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(nil)})
	f.createTopics(m)

	topic := m.MustTopic(orders)
	base := time.Now().Truncate(time.Millisecond)
	var sent []mqueue.Message
	for i := range 30 {
		sent = append(sent, mqueue.Message{
			Key:     fmt.Sprintf("k%d", i%5),
			Value:   []byte(strconv.Itoa(i)),
			Headers: []mqueue.Header{{Key: "h", Value: []byte("x" + strconv.Itoa(i))}},
			Time:    base.Add(time.Duration(i) * time.Millisecond),
		})
	}
	published := publish(t, t.Context(), topic, sent...)
	require.Len(t, published, 30, "one result per message")
	before := time.Now()
	for i := 30; i < 33; i++ {
		published = append(published, publish(t, t.Context(), topic, mqueue.Message{Value: []byte(strconv.Itoa(i))})...)
	}
	for v := 30; v < 33; v++ {
		assert.False(t, published[v].Time.Before(before.Truncate(time.Millisecond)), "message %d without time gets the publish time", v)
	}
	f.run(m)

	got := col.waitN(t, 33, f.timeout)
	byValue := make(map[int]received)
	lastByKey := make(map[string]int)
	partitionByKey := make(map[string]int)
	for _, r := range got {
		v, err := strconv.Atoi(string(r.msg.Value))
		require.NoError(t, err)
		_, dup := byValue[v]
		assert.False(t, dup, "message %d received twice", v)
		byValue[v] = r
		assert.Equal(t, orders, r.msg.Topic, "topic of message %d", v)
		assert.Equal(t, 1, r.msg.Attempt, "attempt of message %d", v)
		assert.NotEmpty(t, r.msg.Position, "position of message %d", v)
		assert.Equal(t, published[v].Partition, r.msg.Partition, "published partition of message %d", v)
		assert.Equal(t, published[v].Position, r.msg.Position, "published position of message %d", v)
		assert.True(t, published[v].Time.Truncate(time.Millisecond).Equal(r.msg.Time.Truncate(time.Millisecond)),
			"published time of message %d: %s, received %s", v, published[v].Time, r.msg.Time)
		assert.True(t, r.deadline, "handler ctx of message %d has a deadline", v)
		if r.msg.Key == "" {
			continue
		}
		if p, ok := partitionByKey[r.msg.Key]; ok {
			assert.Equal(t, p, r.msg.Partition, "key %s stays in one partition", r.msg.Key)
		}
		partitionByKey[r.msg.Key] = r.msg.Partition
		if last, ok := lastByKey[r.msg.Key]; ok {
			assert.Greater(t, v, last, "messages with key %s are in order", r.msg.Key)
		}
		lastByKey[r.msg.Key] = v
		assert.True(t, sent[v].Time.Equal(r.msg.Time), "time of message %d: want %s, got %s", v, sent[v].Time, r.msg.Time)
		assert.Equal(t, sent[v].Headers, r.msg.Headers, "headers of message %d", v)
	}
	assert.Len(t, byValue, 33, "distinct messages")
	partitions := make(map[int]bool)
	for v := 30; v < 33; v++ {
		partitions[byValue[v].msg.Partition] = true
	}
	assert.Len(t, partitions, 3, "messages without key go to every partition in turn")
}

// testConsumerGroups 验证两个消费者（两个消费组）订阅同一个 topic 时各收一份全量。
func testConsumerGroups(t *testing.T, f *fixture) {
	orders := f.name("orders")
	var a, b collector
	m := f.manager(
		f.config(map[string]int{"orders": 2}, map[string]mqueue.ConsumerConfig{"a": {DeadLetterTopic: ptr("")}, "b": {DeadLetterTopic: ptr("")}}),
		mqueue.Consumer{Name: f.name("a"), Topics: []string{orders}, Handler: a.handler(nil)},
		mqueue.Consumer{Name: f.name("b"), Topics: []string{orders}, Handler: b.handler(nil)},
	)
	f.createTopics(m)
	for i := range 10 {
		publish(t, t.Context(), m.MustTopic(orders), mqueue.Message{Key: strconv.Itoa(i), Value: []byte(strconv.Itoa(i))})
	}
	f.run(m)
	a.waitN(t, 10, f.timeout)
	b.waitN(t, 10, f.timeout)
	assert.ElementsMatch(t, a.values(), b.values(), "both groups receive all messages")
}

// testSameGroup 验证同一个消费组的两个实例分摊分区，合起来收到全部消息。
func testSameGroup(t *testing.T, f *fixture) {
	orders := f.name("orders")
	cfg := f.config(map[string]int{"orders": 4}, map[string]mqueue.ConsumerConfig{"c": {DeadLetterTopic: ptr("")}})
	var c1, c2 collector
	m1 := f.manager(cfg, mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: c1.handler(nil)})
	m2 := f.manager(cfg, mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: c2.handler(nil)})
	f.createTopics(m1)
	f.run(m1)
	f.run(m2)

	topic := m1.MustTopic(orders)
	sent := 0
	waitFor(t, f.timeout, "both instances receive messages", func() bool {
		publish(t, t.Context(), topic, mqueue.Message{Key: "k" + strconv.Itoa(sent), Value: []byte(strconv.Itoa(sent))})
		sent++
		return len(c1.all()) > 0 && len(c2.all()) > 0
	})
	for range 20 {
		publish(t, t.Context(), topic, mqueue.Message{Key: "k" + strconv.Itoa(sent), Value: []byte(strconv.Itoa(sent))})
		sent++
	}
	waitFor(t, f.timeout, "receive all messages", func() bool {
		seen := make(map[string]bool)
		for _, v := range append(c1.values(), c2.values()...) {
			seen[v] = true
		}
		return len(seen) == sent
	})
}

// testResumeFromCommit 验证停止时提交了处理完的位置（commit_interval 很长时也一样），重新运行后不再收到处理过的消息，积压为 0。
func testResumeFromCommit(t *testing.T, f *fixture) {
	orders := f.name("orders")
	cfg := f.config(map[string]int{"orders": 2}, map[string]mqueue.ConsumerConfig{
		"c": {CommitInterval: ptr(time.Hour), DeadLetterTopic: ptr("")},
	})
	var first, second collector
	m1 := f.manager(cfg, mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: first.handler(nil)})
	f.createTopics(m1)
	topic := m1.MustTopic(orders)
	for i := range 10 {
		publish(t, t.Context(), topic, mqueue.Message{Key: strconv.Itoa(i), Value: []byte(strconv.Itoa(i))})
	}
	stop := f.run(m1)
	first.waitN(t, 10, f.timeout)
	require.NoError(t, stop(), "stop first run")

	lags, err := m1.Lag(t.Context(), f.name("c"))
	require.NoError(t, err)
	require.Len(t, lags, 2, "lag of each partition")
	for _, l := range lags {
		assert.Zero(t, l.Lag, "lag of partition %d after stop", l.Partition)
		assert.NotEmpty(t, l.Committed, "committed position of partition %d", l.Partition)
	}

	for i := 10; i < 15; i++ {
		publish(t, t.Context(), topic, mqueue.Message{Key: strconv.Itoa(i), Value: []byte(strconv.Itoa(i))})
	}
	m2 := f.manager(cfg, mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: second.handler(nil)})
	f.run(m2)
	second.waitN(t, 5, f.timeout)
	time.Sleep(300 * time.Millisecond) // 给可能被重复投递的消息留出时间
	assert.ElementsMatch(t, []string{"10", "11", "12", "13", "14"}, second.values(), "only new messages after restart")
}

// testCommitInterval 验证 commit_interval 到了以后，即使没有新消息也会提交。
func testCommitInterval(t *testing.T, f *fixture) {
	orders := f.name("orders")
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 2}, map[string]mqueue.ConsumerConfig{
			"c": {CommitInterval: ptr(200 * time.Millisecond), DeadLetterTopic: ptr("")},
		}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(nil)},
	)
	f.createTopics(m)
	for i := range 5 {
		publish(t, t.Context(), m.MustTopic(orders), mqueue.Message{Key: strconv.Itoa(i), Value: []byte(strconv.Itoa(i))})
	}
	f.run(m)
	col.waitN(t, 5, f.timeout)
	waitFor(t, f.timeout, "commit all processed messages", func() bool {
		lags, err := m.Lag(t.Context(), f.name("c"))
		require.NoError(t, err)
		var total int64
		for _, l := range lags {
			total += l.Lag
		}
		return total == 0
	})
}

// testStartLatest 验证 start: latest 的新消费组不处理启动前已有的消息。
func testStartLatest(t *testing.T, f *fixture) {
	orders := f.name("orders")
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 2}, map[string]mqueue.ConsumerConfig{
			"c": {Start: ptr(mqueue.StartLatest), DeadLetterTopic: ptr("")},
		}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(nil)},
	)
	f.createTopics(m)
	topic := m.MustTopic(orders)
	for i := range 5 {
		publish(t, t.Context(), topic, mqueue.Message{Key: strconv.Itoa(i), Value: []byte("old" + strconv.Itoa(i))})
	}
	f.run(m)
	n := 0
	waitFor(t, f.timeout, "receive a message published after start", func() bool {
		publish(t, t.Context(), topic, mqueue.Message{Key: strconv.Itoa(n), Value: []byte("new" + strconv.Itoa(n))})
		n++
		return len(col.all()) > 0
	})
	for _, v := range col.values() {
		assert.NotContains(t, v, "old", "message published before start")
	}
}

// testGracefulStop 验证停止时等正在处理的消息处理完：处理函数的 ctx 不被取消，处理完的消息已提交，重新运行后不再收到。
func testGracefulStop(t *testing.T, f *fixture) {
	orders := f.name("orders")
	cfg := f.config(map[string]int{"orders": 1}, map[string]mqueue.ConsumerConfig{"c": {DeadLetterTopic: ptr("")}})
	started := make(chan struct{})
	var startOnce sync.Once
	var ctxErr error
	var col, after collector
	slow := col.handler(func(ctx context.Context, msg mqueue.Message) error {
		startOnce.Do(func() { close(started) })
		time.Sleep(300 * time.Millisecond)
		ctxErr = ctx.Err()
		return nil
	})
	m1 := f.manager(cfg, mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: slow})
	f.createTopics(m1)
	topic := m1.MustTopic(orders)
	publish(t, t.Context(), topic, mqueue.Message{Value: []byte("slow")})
	stop := f.run(m1)
	select {
	case <-started:
	case <-time.After(f.timeout):
		t.Fatal("handler not called")
	}
	require.NoError(t, stop(), "stop while handling")
	assert.NoError(t, ctxErr, "handler ctx is not canceled on stop")

	publish(t, t.Context(), topic, mqueue.Message{Value: []byte("next")})
	m2 := f.manager(cfg, mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: after.handler(nil)})
	f.run(m2)
	after.waitN(t, 1, f.timeout)
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, []string{"next"}, after.values(), "the message being handled on stop is committed")
}

// testRetryThenDeadLetter 验证原地重试、转到重试 topic 后按延迟再处理、最后转进死信，以及各阶段的消息字段和死信的 header。
func testRetryThenDeadLetter(t *testing.T, f *fixture) {
	orders, retry, dlq := f.name("orders"), f.name("retry"), f.name("dlq")
	const delay = 200 * time.Millisecond
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 2, "retry": 2, "dlq": 1}, map[string]mqueue.ConsumerConfig{
			"c": {
				Attempts:        ptr(2),
				Retry:           []mqueue.RetryConfig{{Delay: delay, Topic: retry}},
				DeadLetterTopic: ptr(dlq),
			},
		}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(func(context.Context, mqueue.Message) error {
			return errors.New("boom")
		})},
	)
	f.createTopics(m)
	base := time.Now().Truncate(time.Millisecond)
	headers := []mqueue.Header{{Key: "h", Value: []byte("x")}}
	published := publish(t, t.Context(), m.MustTopic(orders), mqueue.Message{Key: "k", Value: []byte("v"), Headers: headers, Time: base})
	f.run(m)

	got := col.waitN(t, 3, f.timeout)
	first := got[0].msg
	assert.Equal(t, published[0].Position, first.Position, "the handler sees the published position")
	for i, r := range got[:3] {
		assert.Equal(t, i+1, r.msg.Attempt, "attempt %d", i)
		assert.Equal(t, orders, r.msg.Topic, "attempt %d sees the original topic", i+1)
		assert.Equal(t, first.Partition, r.msg.Partition, "attempt %d sees the original partition", i+1)
		assert.Equal(t, first.Position, r.msg.Position, "attempt %d sees the original position", i+1)
		assert.True(t, base.Equal(r.msg.Time), "attempt %d sees the original time", i+1)
		assert.Equal(t, headers, r.msg.Headers, "attempt %d sees only business headers", i+1)
	}
	assert.GreaterOrEqual(t, got[2].at.Sub(got[1].at), delay-50*time.Millisecond, "retry waits for the delay")

	rec := f.readOne(m, dlq)
	assert.Equal(t, "k", rec.Key)
	assert.Equal(t, "v", string(rec.Value))
	h := headerMap(rec.Headers)
	assert.Equal(t, "x", h["h"])
	assert.Equal(t, orders, h[mqueue.HeaderTopic])
	assert.Equal(t, strconv.Itoa(first.Partition), h[mqueue.HeaderPartition])
	assert.Equal(t, first.Position, h[mqueue.HeaderPosition])
	assert.Equal(t, "3", h[mqueue.HeaderAttempts])
	assert.Equal(t, f.name("c"), h[mqueue.HeaderConsumer])
	assert.Equal(t, "boom", h[mqueue.HeaderError])
	ts, err := time.Parse(time.RFC3339Nano, h[mqueue.HeaderTime])
	require.NoError(t, err)
	assert.True(t, base.Equal(ts), "original time in dead letter")
	assert.Len(t, col.all(), 3, "no more attempts after the dead letter")
}

// testPermanent 验证处理函数返回 Permanent 时跳过原地重试和重试 topic，直接转进死信。
func testPermanent(t *testing.T, f *fixture) {
	orders, retry, dlq := f.name("orders"), f.name("retry"), f.name("dlq")
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 1, "retry": 1, "dlq": 1}, map[string]mqueue.ConsumerConfig{
			"c": {
				Attempts:        ptr(3),
				Retry:           []mqueue.RetryConfig{{Delay: 50 * time.Millisecond, Topic: retry}},
				DeadLetterTopic: ptr(dlq),
			},
		}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(func(context.Context, mqueue.Message) error {
			return mqueue.Permanent(errors.New("bad input"))
		})},
	)
	f.createTopics(m)
	publish(t, t.Context(), m.MustTopic(orders), mqueue.Message{Key: "k", Value: []byte("v")})
	f.run(m)

	rec := f.readOne(m, dlq)
	h := headerMap(rec.Headers)
	assert.Equal(t, "1", h[mqueue.HeaderAttempts])
	assert.Equal(t, "bad input", h[mqueue.HeaderError])
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, col.all(), 1, "handled only once")
}

// testDrop 验证 dead_letter_topic 为空时，重试都失败的消息被丢弃，同一个分区后面的消息继续处理。
func testDrop(t *testing.T, f *fixture) {
	orders := f.name("orders")
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 1}, map[string]mqueue.ConsumerConfig{"c": {Attempts: ptr(2), DeadLetterTopic: ptr("")}}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(func(_ context.Context, msg mqueue.Message) error {
			if string(msg.Value) == "bad" {
				return errors.New("boom")
			}
			return nil
		})},
	)
	f.createTopics(m)
	topic := m.MustTopic(orders)
	publish(t, t.Context(), topic, mqueue.Message{Key: "k", Value: []byte("bad")}, mqueue.Message{Key: "k", Value: []byte("good")})
	f.run(m)
	col.waitN(t, 3, f.timeout)
	assert.Equal(t, []string{"bad", "bad", "good"}, col.values())
}

// testTenant 验证发送时 ctx 里的租户 ID 放回处理函数的 ctx，转到重试 topic 后也一样。
func testTenant(t *testing.T, f *fixture) {
	orders, retry := f.name("orders"), f.name("retry")
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 1, "retry": 1}, map[string]mqueue.ConsumerConfig{
			"c": {Retry: []mqueue.RetryConfig{{Delay: 50 * time.Millisecond, Topic: retry}}, DeadLetterTopic: ptr("")},
		}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: col.handler(func(_ context.Context, msg mqueue.Message) error {
			if msg.Attempt == 1 {
				return errors.New("first attempt fails")
			}
			return nil
		})},
	)
	f.createTopics(m)
	ctx := mtenant.WithID(t.Context(), "shop_1")
	publish(t, ctx, m.MustTopic(orders), mqueue.Message{Key: "k", Value: []byte("v")})
	f.run(m)
	got := col.waitN(t, 2, f.timeout)
	for _, r := range got {
		assert.Equal(t, "shop_1", r.tenant, "tenant of attempt %d", r.msg.Attempt)
		assert.Empty(t, r.msg.Headers, "tenant header is not a business header")
	}
}

// testCheckTopics 验证 topic 不存在、分区数和配置不一致时 CheckTopics 和 Run 都返回 ErrTopicMismatch。
func testCheckTopics(t *testing.T, f *fixture) {
	orders := f.name("orders")
	m := f.manager(f.config(map[string]int{"orders": 2}, map[string]mqueue.ConsumerConfig{"c": {DeadLetterTopic: ptr("")}}),
		mqueue.Consumer{Name: f.name("c"), Topics: []string{orders}, Handler: func(context.Context, mqueue.Message) error { return nil }})
	assert.ErrorIs(t, m.CheckTopics(t.Context()), mqueue.ErrTopicMismatch, "topic does not exist")
	assert.ErrorIs(t, m.Run(t.Context()), mqueue.ErrTopicMismatch, "run checks topics")

	f.createTopics(m)
	assert.NoError(t, m.CheckTopics(t.Context()))
	infos, err := m.Topics(t.Context())
	require.NoError(t, err)
	require.Len(t, infos, 1)
	assert.Equal(t, mqueue.TopicStatus{Name: orders, Exists: true, Partitions: 2}, infos[0].Status)

	other := f.manager(f.config(map[string]int{"orders": 3}, nil))
	err = other.CheckTopics(t.Context())
	assert.ErrorIs(t, err, mqueue.ErrTopicMismatch, "partitions differ from the config")
	assert.ErrorContains(t, err, "has 2 partitions")
}

// testReadAndCommitOffset 验证不加入消费组按位置读（从最早、从某个位置含它、读到末尾、空分区），
// 以及从外部设置消费组的提交位置后，Lag 和 Consume 都从这个位置之后算起。
func testReadAndCommitOffset(t *testing.T, f *fixture) {
	orders := f.name("orders")
	m := f.manager(f.config(map[string]int{"orders": 2}, nil))
	f.createTopics(m)
	conn, err := m.Conn("default")
	require.NoError(t, err)
	ctx := t.Context()
	recs := make([]mqueue.Record, 5)
	for i := range recs {
		recs[i] = mqueue.Record{Topic: orders, Partition: 0, Key: "k", Value: []byte(strconv.Itoa(i)), Time: time.Now()}
	}
	require.NoError(t, conn.Publish(ctx, recs))
	values := func(rs []mqueue.Record) []string {
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = string(r.Value)
		}
		return out
	}

	got, err := conn.Read(ctx, orders, 0, "", 3)
	require.NoError(t, err)
	assert.Equal(t, []string{"0", "1", "2"}, values(got), "from the earliest")
	for i, r := range got {
		assert.Equal(t, recs[i].Position, r.Position, "position of record %d", i)
		assert.Equal(t, orders, r.Topic)
		assert.Equal(t, 0, r.Partition)
		assert.Equal(t, "k", r.Key)
	}
	got, err = conn.Read(ctx, orders, 0, recs[3].Position, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"3", "4"}, values(got), "from a position, inclusive, up to the end")
	got, err = conn.Read(ctx, orders, 1, "", 10)
	require.NoError(t, err)
	assert.Empty(t, got, "empty partition")

	group := f.name("cursor")
	require.NoError(t, conn.CommitOffset(ctx, group, orders, 0, recs[2].Position))
	lags, err := conn.Lag(ctx, group, []string{orders})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.PartitionLag{
		{Topic: orders, Partition: 0, Committed: recs[2].Position, Lag: 2},
		{Topic: orders, Partition: 1},
	}, lags)
	assert.Equal(t, "3", string(f.readFirst(m, orders, group).Value), "consume continues after the committed position")
}

// testDeadLetters 验证查看、跳过、重新处理死信：死信带着原消息的信息；跳过和重新处理都移动游标，跳过的还能按位置查看；
// 重新处理的死信写到第一个重试 topic，由运行中的消费者接着处理，处理次数累加，租户 ID 不变。
func testDeadLetters(t *testing.T, f *fixture) {
	orders, retry, dlq := f.name("orders"), f.name("retry"), f.name("dlq")
	name := f.name("c")
	var failing atomic.Bool
	failing.Store(true)
	var col collector
	m := f.manager(
		f.config(map[string]int{"orders": 2, "retry": 1, "dlq": 2}, map[string]mqueue.ConsumerConfig{
			"c": {Retry: []mqueue.RetryConfig{{Delay: 50 * time.Millisecond, Topic: retry}}, DeadLetterTopic: ptr(dlq)},
		}),
		mqueue.Consumer{Name: name, Topics: []string{orders}, Handler: col.handler(func(context.Context, mqueue.Message) error {
			if failing.Load() {
				return errors.New("boom")
			}
			return nil
		})},
	)
	f.createTopics(m)
	headers := []mqueue.Header{{Key: "h", Value: []byte("x")}}
	var msgs []mqueue.Message
	for i := range 4 {
		msgs = append(msgs, mqueue.Message{Key: "k" + strconv.Itoa(i), Value: []byte(strconv.Itoa(i)), Headers: headers})
	}
	published := publish(t, mtenant.WithID(t.Context(), "shop_1"), m.MustTopic(orders), msgs...)
	f.run(m)
	pending := func() int64 {
		lags, err := m.DeadLetterLag(t.Context(), name)
		require.NoError(t, err)
		var n int64
		for _, l := range lags {
			n += l.Lag
		}
		return n
	}
	waitFor(t, f.timeout, "4 dead letters", func() bool { return pending() == 4 })

	letters, err := m.DeadLetters(t.Context(), name, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, letters, 4)
	assert.True(t, slices.IsSortedFunc(letters, func(a, b mqueue.DeadLetter) int { return a.Partition - b.Partition }), "sorted by partition")
	for _, dl := range letters {
		i, err := strconv.Atoi(string(dl.Message.Value))
		require.NoError(t, err)
		assert.Equal(t, msgs[i].Key, dl.Message.Key)
		assert.Equal(t, orders, dl.Message.Topic, "original topic")
		assert.Equal(t, published[i].Partition, dl.Message.Partition, "original partition")
		assert.Equal(t, published[i].Position, dl.Message.Position, "original position")
		assert.True(t, published[i].Time.Equal(dl.Message.Time), "original time")
		assert.Equal(t, headers, dl.Message.Headers, "only business headers")
		assert.Equal(t, 2, dl.Attempts, "one attempt in place and one in the retry topic")
		assert.Equal(t, "boom", dl.Error)
		assert.Equal(t, "shop_1", dl.Tenant)
	}
	in1, err := m.DeadLetters(t.Context(), name, mqueue.DeadLetterFilter{Partitions: []int{1}})
	require.NoError(t, err)
	var want1 []mqueue.DeadLetter
	for _, dl := range letters {
		if dl.Partition == 1 {
			want1 = append(want1, dl)
		}
	}
	assert.Equal(t, want1, in1, "only the dead letters of partition 1")

	first := letters[0]
	got, err := m.DeadLetter(t.Context(), name, first.Partition, first.Position)
	require.NoError(t, err)
	assert.Equal(t, first, got)

	progress, err := m.SkipDeadLetters(t.Context(), name, mqueue.DeadLetterFilter{Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: first.Partition, Count: 1, Position: first.Position}}, progress)
	assert.Equal(t, int64(3), pending(), "skipped")
	got, err = m.DeadLetter(t.Context(), name, first.Partition, first.Position)
	require.NoError(t, err, "a skipped dead letter can still be read")
	assert.Equal(t, first, got)

	failing.Store(false)
	before := len(col.all())
	progress, err = m.ReplayDeadLetters(t.Context(), name, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	moved := 0
	for _, p := range progress {
		moved += p.Count
	}
	assert.Equal(t, 3, moved, "the rest are replayed")
	assert.Equal(t, int64(0), pending(), "nothing left")
	replayed := col.waitN(t, before+3, f.timeout)[before:]
	var want, values []string
	for _, dl := range letters[1:] {
		want = append(want, string(dl.Message.Value))
	}
	for _, r := range replayed {
		values = append(values, string(r.msg.Value))
		assert.Equal(t, 3, r.msg.Attempt, "attempts continue")
		assert.Equal(t, orders, r.msg.Topic, "original topic")
		assert.Equal(t, headers, r.msg.Headers, "only business headers")
		assert.Equal(t, "shop_1", r.tenant)
	}
	assert.ElementsMatch(t, want, values, "the skipped one is not replayed")

	progress, err = m.ReplayDeadLetters(t.Context(), name, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Empty(t, progress, "nothing to replay")
	time.Sleep(100 * time.Millisecond)
	assert.Len(t, col.all(), before+3, "handled once after the replay")
}

// testWriter 把日志写到 t.Log，只在测试失败或 -v 时显示。
type testWriter struct{ t testing.TB }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}

// headerMap 把 header 转成 key → 值，同名的取最后一个。
func headerMap(hs []mqueue.Header) map[string]string {
	m := make(map[string]string, len(hs))
	for _, h := range hs {
		m[h.Key] = string(h.Value)
	}
	return m
}

// randomHex 返回 n 个随机字节的十六进制字符串。
func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err, "random")
	return hex.EncodeToString(b)
}

// publish 发送 msgs，失败时让测试立即失败，返回发送结果。
func publish(t *testing.T, ctx context.Context, topic *mqueue.Topic, msgs ...mqueue.Message) []mqueue.PublishResult {
	t.Helper()
	p, err := topic.Publish(ctx, msgs...)
	require.NoError(t, err, "publish to %s", topic.Name())
	require.Len(t, p, len(msgs), "one result per message")
	return p
}

// ptr 返回 v 的指针，用来填写配置里的可选项。
func ptr[T any](v T) *T { return &v }
