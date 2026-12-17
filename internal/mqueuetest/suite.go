// Package mqueuetest 是 mqueue 各驱动共用的一致性测试，以及只给测试用的进程内驱动 memory（见 MemoryDriver）。
//
// 同一套用例验证契约：按 key 分区且同一个 key 有序、发送返回的分区和位置就是处理时看到的、不同消费组各收一份全量、
// 同一个消费组分摊分区、停止后从提交的位置继续、停止时等正在处理的消息处理完并提交、新消费组从 earliest 或 latest 开始、
// 原地重试后进死信、Permanent 直接进死信、drop 时丢弃、租户 ID 随消息传递、topic 不存在时不自动建、
// 查看跳过重新处理死信。各驱动的测试提供一个 Backend 后调用 Run：
//
//	func TestConformance(t *testing.T) {
//		mqueuetest.Run(t, mqueuetest.Backend{
//			Driver:     "database",
//			Connection: func(t *testing.T) map[string]any { return map[string]any{...} },
//			Env:        func(t *testing.T) mqueue.Env { return mqueue.Env{DB: newTestDB(t)} },
//		})
//	}
//
// 每个用例用随机前缀命名 topic 和消费组，多个用例可以共用一个后端。
package mqueuetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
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
	// Connection 返回 connection 块里 driver 之外的项，每个用例调用一次。同一个用例里用这份参数创建的多个连接要读写同一份数据。
	Connection func(t *testing.T) map[string]any
	// Producer 是生产者里 name、delivery_timeout 之外的项，如 Kafka 的 acks。
	Producer map[string]any
	// Env 返回驱动用到的共享资源，每个用例调用一次；为 nil 时用零值。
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
		{"SendConsume", testSendConsume},
		{"NoKey", testNoKey},
		{"ConsumerGroups", testConsumerGroups},
		{"SameGroup", testSameGroup},
		{"ResumeFromCommit", testResumeFromCommit},
		{"CommitOnStop", testCommitOnStop},
		{"CreateGroup", testCreateGroup},
		{"GracefulStop", testGracefulStop},
		{"RetryThenDeadLetter", testRetryThenDeadLetter},
		{"Permanent", testPermanent},
		{"Drop", testDrop},
		{"Tenant", testTenant},
		{"MissingTopic", testMissingTopic},
		{"DeadLetters", testDeadLetters},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.fn(t, newFixture(t, b))
		})
	}
}

// 用例里固定的名字。
const (
	connName     = "main"
	producerName = "default"
)

// fixture 是一个用例用到的后端参数和命名前缀。
type fixture struct {
	t       *testing.T
	b       Backend
	conn    map[string]any
	env     mqueue.Env
	prefix  string // topic 名、消费组 ID 的前缀
	timeout time.Duration
}

// newFixture 为一个用例准备后端参数和随机前缀。
func newFixture(t *testing.T, b Backend) *fixture {
	f := &fixture{t: t, b: b, conn: b.Connection(t), prefix: "t" + randomHex(t, 4), timeout: b.Timeout}
	if b.Env != nil {
		f.env = b.Env(t)
	}
	if f.timeout == 0 {
		f.timeout = 10 * time.Second
	}
	return f
}

// randomHex 返回 n 个随机字节的十六进制写法。
func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

// name 返回加上用例前缀的名字。
func (f *fixture) name(s string) string { return f.prefix + "-" + s }

// topic 返回一个 topic 的声明，name 不带前缀，保留 1 小时。
func (f *fixture) topic(name string, partitions int) mqueue.TopicConfig {
	return Topic(f.name(name), partitions, time.Hour)
}

// group 返回一个消费组，id 和 topics 都不带前缀，各项的值见 Group。
func (f *fixture) group(id string, topics ...string) mqueue.ConsumerConfig {
	names := make([]string, len(topics))
	for i, t := range topics {
		names[i] = f.name(t)
	}
	return Group(f.name(id), names...)
}

// deadLetter 把消费组 c 改成失败后进死信 topic（不带前缀），最多处理 attempts 次，间隔 10 毫秒起。
func (f *fixture) deadLetter(c mqueue.ConsumerConfig, topic string, attempts int) mqueue.ConsumerConfig {
	c = DeadLetter(c, f.name(topic))
	c.Attempts = &attempts
	c.Backoff = Ptr(10 * time.Millisecond)
	return c
}

// config 返回只有一个连接 main 的配置，上面有生产者 default。
func (f *fixture) config(topics []mqueue.TopicConfig, groups ...mqueue.ConsumerConfig) mqueue.Config {
	return mqueue.Config{{
		Name:       connName,
		Connection: mqueue.BackendConfig{Driver: f.b.Driver, Options: f.conn},
		Topics:     topics,
		Producers:  []mqueue.ProducerConfig{Producer(producerName, f.b.Producer)},
		Consumers:  groups,
	}}
}

// open 按 cfg 创建 Manager，返回它的连接 main；用例结束时关闭。不建 topic。
func (f *fixture) open(cfg mqueue.Config) (*mqueue.Manager, *mqueue.Connection) {
	f.t.Helper()
	m, err := mqueue.New(cfg, f.env, mqueue.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(f.t, err)
	f.t.Cleanup(func() { assert.NoError(f.t, m.Close()) })
	return m, m.MustConnection(connName)
}

// setup 同 open，并把声明的 topic 都建出来。
func (f *fixture) setup(cfg mqueue.Config) (*mqueue.Manager, *mqueue.Connection) {
	f.t.Helper()
	m, c := f.open(cfg)
	for _, spec := range c.TopicSpecs() {
		_, err := c.CreateTopic(f.ctx(), spec.Name)
		require.NoError(f.t, err)
	}
	return m, c
}

// ctx 返回用例里调用后端时用的 ctx，用例结束时取消。
func (f *fixture) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 3*f.timeout)
	f.t.Cleanup(cancel)
	return ctx
}

// send 用生产者 default 把 msgs 发到 topic（不带前缀）。
func (f *fixture) send(c *mqueue.Connection, topic string, msgs ...mqueue.Message) []mqueue.SendResult {
	f.t.Helper()
	res, err := c.MustProducer(producerName).Send(f.ctx(), f.name(topic), msgs...)
	require.NoError(f.t, err)
	require.Len(f.t, res, len(msgs))
	return res
}

// run 在后台运行 m 上注册的所有消费者，返回的 stop 停止它们并检查 Run 返回 nil；用例结束时自动停止。
func (f *fixture) run(m *mqueue.Manager) (stop func()) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				assert.NoError(f.t, err)
			case <-time.After(3 * f.timeout):
				f.t.Error("Run did not return after its context was canceled")
			}
		})
	}
	f.t.Cleanup(stop)
	return stop
}

// sink 把处理函数收到的消息放进 channel。
type sink chan mqueue.TopicMessage

// newSink 创建一个容量足够大的 sink。
func newSink() sink { return make(sink, 1000) }

// handle 是处理函数：收下消息，返回 nil。
func (s sink) handle(_ context.Context, msg mqueue.TopicMessage) error {
	s <- msg
	return nil
}

// receive 等 s 收到 n 条消息，超时就让用例失败。
func (f *fixture) receive(s sink, n int) []mqueue.TopicMessage {
	f.t.Helper()
	out := make([]mqueue.TopicMessage, 0, n)
	timeout := time.After(f.timeout)
	for len(out) < n {
		select {
		case msg := <-s:
			out = append(out, msg)
		case <-timeout:
			require.FailNowf(f.t, "timed out waiting for messages", "got %d of %d", len(out), n)
		}
	}
	return out
}

// quiet 检查 s 在一小段时间里没有再收到消息。
func (f *fixture) quiet(s sink) {
	f.t.Helper()
	select {
	case msg := <-s:
		assert.Failf(f.t, "unexpected message", "topic %s partition %d offset %d value %q", msg.Topic, msg.Partition, msg.Offset, msg.Value)
	case <-time.After(300 * time.Millisecond):
	}
}

// values 返回消息的内容。
func values(msgs []mqueue.TopicMessage) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = string(m.Value)
	}
	return out
}

// totalLag 返回消费组（不带前缀）在所有分区上的积压之和。
func (f *fixture) totalLag(c *mqueue.Connection, group string) int64 {
	f.t.Helper()
	lags, err := c.Lag(f.ctx(), f.name(group))
	require.NoError(f.t, err)
	var n int64
	for _, l := range lags {
		n += l.Lag
	}
	return n
}

// pendingDeadLetters 返回消费组（不带前缀）待处理的死信条数。
func (f *fixture) pendingDeadLetters(c *mqueue.Connection, group string) int64 {
	f.t.Helper()
	ps, err := c.DeadLetterPending(f.ctx(), f.name(group))
	require.NoError(f.t, err)
	var n int64
	for _, p := range ps {
		n += p.Pending
	}
	return n
}

func testSendConsume(t *testing.T, f *fixture) {
	const partitions = 3
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", partitions)}, f.group("g", "orders")))
	s := newSink()
	c.MustConsumer(f.name("g"), s.handle)

	// 前 6 条一条一条发，后 6 条一次发
	const n = 12
	msgs := make([]mqueue.Message, n)
	for i := range msgs {
		msgs[i] = mqueue.Message{
			Key:     "k" + strconv.Itoa(i%4),
			Value:   []byte("v" + strconv.Itoa(i)),
			Headers: map[string]string{"n": strconv.Itoa(i), "trace-id": "abc"},
		}
	}
	var results []mqueue.SendResult
	for _, msg := range msgs[:6] {
		results = append(results, f.send(c, "orders", msg)...)
	}
	results = append(results, f.send(c, "orders", msgs[6:]...)...)

	last := make(map[int]int64) // 分区 → 上一条的位置
	for i, r := range results {
		assert.Equal(t, mqueue.KeyPartition(msgs[i].Key, partitions), r.Partition, "message %d goes to the partition of its key", i)
		if prev, ok := last[r.Partition]; ok {
			assert.Greater(t, r.Offset, prev, "offsets grow within a partition")
		}
		last[r.Partition] = r.Offset
	}

	f.run(m)
	got := f.receive(s, n)
	seen := make(map[string]int) // key → 上一条的序号
	for _, msg := range got {
		i, err := strconv.Atoi(msg.Headers["n"])
		require.NoError(t, err)
		assert.Equal(t, f.name("orders"), msg.Topic)
		assert.Equal(t, msgs[i].Key, msg.Key)
		assert.Equal(t, msgs[i].Value, msg.Value)
		assert.Equal(t, msgs[i].Headers, msg.Headers, "only the headers of the business")
		assert.Equal(t, results[i].Partition, msg.Partition)
		assert.Equal(t, results[i].Offset, msg.Offset)
		assert.Equal(t, 1, msg.Attempt)
		assert.WithinDuration(t, time.Now(), msg.Time, 5*time.Minute)
		if prev, ok := seen[msg.Key]; ok {
			assert.Greater(t, i, prev, "messages of key %s arrive in the order they were sent", msg.Key)
		}
		seen[msg.Key] = i
	}
	f.quiet(s)
}

func testNoKey(t *testing.T, f *fixture) {
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("events", 3)}, f.group("g", "events")))
	s := newSink()
	c.MustConsumer(f.name("g"), s.handle)

	res := f.send(c, "events", mqueue.Message{Value: []byte("no key")}, mqueue.Message{Key: "k"})
	for _, r := range res {
		assert.GreaterOrEqual(t, r.Partition, 0)
		assert.Less(t, r.Partition, 3)
	}
	f.run(m)
	byKey := make(map[string]mqueue.TopicMessage)
	for _, msg := range f.receive(s, 2) {
		byKey[msg.Key] = msg
	}
	require.Len(t, byKey, 2)
	assert.Equal(t, "no key", string(byKey[""].Value))
	assert.Empty(t, byKey[""].Headers)
	assert.Empty(t, byKey["k"].Value, "an empty value stays empty")
}

func testConsumerGroups(t *testing.T, f *fixture) {
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 2)},
		f.group("mail", "orders"), f.group("stock", "orders")))
	mail, stock := newSink(), newSink()
	c.MustConsumer(f.name("mail"), mail.handle)
	c.MustConsumer(f.name("stock"), stock.handle)

	want := []string{"a", "b", "c", "d", "e"}
	for _, v := range want {
		f.send(c, "orders", mqueue.Message{Key: v, Value: []byte(v)})
	}
	f.run(m)
	assert.ElementsMatch(t, want, values(f.receive(mail, len(want))), "every group gets every message")
	assert.ElementsMatch(t, want, values(f.receive(stock, len(want))), "every group gets every message")
}

func testSameGroup(t *testing.T, f *fixture) {
	cfg := f.config([]mqueue.TopicConfig{f.topic("orders", 4)}, f.group("g", "orders"))
	m1, c1 := f.setup(cfg)
	m2, c2 := f.open(cfg)
	s := newSink()
	c1.MustConsumer(f.name("g"), s.handle)
	c2.MustConsumer(f.name("g"), s.handle)
	stop1 := f.run(m1)
	f.run(m2)

	// 等所有内容都到齐：投递是至少一次，分区重新分配时可能重复，所以按内容去重
	receiveAll := func(want []string) {
		t.Helper()
		left := make(map[string]bool, len(want))
		for _, v := range want {
			left[v] = true
		}
		timeout := time.After(f.timeout)
		for len(left) > 0 {
			select {
			case msg := <-s:
				delete(left, string(msg.Value))
			case <-timeout:
				require.FailNowf(t, "timed out waiting for messages", "%d not received", len(left))
			}
		}
	}

	var first []string
	for i := range 20 {
		v := "a" + strconv.Itoa(i)
		first = append(first, v)
		f.send(c1, "orders", mqueue.Message{Key: v, Value: []byte(v)})
	}
	receiveAll(first)

	// 一个成员离开后，它的分区由剩下的成员接着处理
	stop1()
	var second []string
	for i := range 10 {
		v := "b" + strconv.Itoa(i)
		second = append(second, v)
		f.send(c2, "orders", mqueue.Message{Key: v, Value: []byte(v)})
	}
	receiveAll(second)
}

func testResumeFromCommit(t *testing.T, f *fixture) {
	cfg := f.config([]mqueue.TopicConfig{f.topic("orders", 1)}, f.group("g", "orders"))
	m1, c1 := f.setup(cfg)
	s1 := newSink()
	c1.MustConsumer(f.name("g"), s1.handle)
	stop := f.run(m1)
	f.send(c1, "orders", mqueue.Message{Value: []byte("a")}, mqueue.Message{Value: []byte("b")}, mqueue.Message{Value: []byte("c")})
	assert.Equal(t, []string{"a", "b", "c"}, values(f.receive(s1, 3)))
	stop()
	assert.Zero(t, f.totalLag(c1, "g"), "everything handled is committed")

	f.send(c1, "orders", mqueue.Message{Value: []byte("d")}, mqueue.Message{Value: []byte("e")})
	assert.EqualValues(t, 2, f.totalLag(c1, "g"))

	m2, c2 := f.open(cfg)
	s2 := newSink()
	c2.MustConsumer(f.name("g"), s2.handle)
	f.run(m2)
	assert.Equal(t, []string{"d", "e"}, values(f.receive(s2, 2)), "a restarted consumer continues after the committed offset")
	f.quiet(s2)
}

func testCommitOnStop(t *testing.T, f *fixture) {
	g := f.group("g", "orders")
	g.AutoCommitInterval = Ptr(time.Hour)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1)}, g))
	s := newSink()
	c.MustConsumer(f.name("g"), s.handle)
	stop := f.run(m)
	f.send(c, "orders", mqueue.Message{Value: []byte("a")}, mqueue.Message{Value: []byte("b")})
	f.receive(s, 2)
	assert.EqualValues(t, 2, f.totalLag(c, "g"), "nothing is committed before auto_commit_interval")
	stop()
	assert.Zero(t, f.totalLag(c, "g"), "stopping commits what was handled")
}

func testCreateGroup(t *testing.T, f *fixture) {
	latest := f.group("latest", "orders")
	latest.AutoOffsetReset = string(mqueue.OffsetLatest)
	earliest := f.deadLetter(f.group("earliest", "orders"), "dlq", 1)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1), f.topic("dlq", 2)}, latest, earliest))
	ls, es := newSink(), newSink()
	c.MustConsumer(f.name("latest"), ls.handle)
	c.MustConsumer(f.name("earliest"), es.handle)

	old := f.send(c, "orders", mqueue.Message{Value: []byte("old")})

	lags, err := c.Lag(f.ctx(), f.name("earliest"))
	require.NoError(t, err)
	require.Len(t, lags, 1)
	assert.Equal(t, mqueue.PartitionLag{Topic: f.name("orders"), Partition: 0, Committed: -1, Lag: 1}, lags[0], "nothing committed yet")

	n, dead, err := c.CreateGroup(f.ctx(), f.name("latest"))
	require.NoError(t, err)
	assert.Equal(t, 1, n, "one partition of orders")
	assert.Zero(t, dead, "no dead letter topic")
	n, dead, err = c.CreateGroup(f.ctx(), f.name("earliest"))
	require.NoError(t, err)
	assert.Equal(t, 1, n, "one partition of orders")
	assert.Equal(t, 2, dead, "two partitions of the dead letter topic")
	n, dead, err = c.CreateGroup(f.ctx(), f.name("earliest"))
	require.NoError(t, err)
	assert.Zero(t, n+dead, "creating again changes nothing")

	lags, err = c.Lag(f.ctx(), f.name("earliest"))
	require.NoError(t, err)
	assert.Equal(t, []mqueue.PartitionLag{{Topic: f.name("orders"), Partition: 0, Committed: old[0].Offset, Lag: 1}}, lags)
	assert.Zero(t, f.totalLag(c, "latest"), "latest starts at the end")

	f.send(c, "orders", mqueue.Message{Value: []byte("new")})
	f.run(m)
	assert.Equal(t, []string{"new"}, values(f.receive(ls, 1)), "latest skips what was sent before the group was created")
	assert.Equal(t, []string{"old", "new"}, values(f.receive(es, 2)))
	f.quiet(ls)
}

func testGracefulStop(t *testing.T, f *fixture) {
	cfg := f.config([]mqueue.TopicConfig{f.topic("orders", 1)}, f.group("g", "orders"))
	m, c := f.setup(cfg)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	c.MustConsumer(f.name("g"), func(ctx context.Context, _ mqueue.TopicMessage) error {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return ctx.Err() // 停止消费不取消处理函数的 ctx
		}
		return nil
	})
	f.send(c, "orders", mqueue.Message{Value: []byte("a")}, mqueue.Message{Value: []byte("b")})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx) }()
	t.Cleanup(cancel)
	select {
	case <-started:
	case <-time.After(f.timeout):
		require.FailNow(t, "the handler was not called")
	}
	cancel()
	select {
	case err := <-done:
		require.FailNowf(t, "Run returned while a handler was still running", "%v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(f.timeout):
		require.FailNow(t, "Run did not return")
	}
	assert.EqualValues(t, 1, calls.Load(), "no new message is taken after stopping")
	assert.EqualValues(t, 1, f.totalLag(c, "g"), "the message that finished is committed")
}

func testRetryThenDeadLetter(t *testing.T, f *fixture) {
	g := f.deadLetter(f.group("g", "orders"), "dlq", 3)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1), f.topic("dlq", 1)}, g))
	s := newSink()
	var mu sync.Mutex
	var attempts []int
	c.MustConsumer(f.name("g"), func(ctx context.Context, msg mqueue.TopicMessage) error {
		if string(msg.Value) == "bad" {
			mu.Lock()
			attempts = append(attempts, msg.Attempt)
			mu.Unlock()
			return errors.New("boom")
		}
		return s.handle(ctx, msg)
	})
	res := f.send(c, "orders",
		mqueue.Message{Key: "k1", Value: []byte("bad"), Headers: map[string]string{"h": "1"}},
		mqueue.Message{Key: "k2", Value: []byte("good")})
	stop := f.run(m)
	assert.Equal(t, []string{"good"}, values(f.receive(s, 1)), "the partition moves on after the dead letter is written")
	stop()

	mu.Lock()
	assert.Equal(t, []int{1, 2, 3}, attempts)
	mu.Unlock()
	assert.Zero(t, f.totalLag(c, "g"))

	pending, err := c.DeadLetterPending(f.ctx(), f.name("g"))
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, f.name("dlq"), pending[0].Topic)
	assert.EqualValues(t, 1, pending[0].Pending)
	assert.WithinDuration(t, time.Now(), pending[0].Oldest, 5*time.Minute)

	dead, err := c.DeadLetters(f.ctx(), f.name("g"), mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	d := dead[0]
	assert.Equal(t, f.name("dlq"), d.Topic)
	assert.Equal(t, f.name("g"), d.GroupID)
	assert.Equal(t, 3, d.Attempts)
	assert.Equal(t, "boom", d.Error)
	assert.Empty(t, d.Tenant)
	assert.Equal(t, f.name("orders"), d.Message.Topic, "the dead letter carries where the message came from")
	assert.Equal(t, res[0].Partition, d.Message.Partition)
	assert.Equal(t, res[0].Offset, d.Message.Offset)
	assert.Equal(t, "k1", d.Message.Key)
	assert.Equal(t, "bad", string(d.Message.Value))
	assert.Equal(t, map[string]string{"h": "1"}, d.Message.Headers)
	assert.Equal(t, 3, d.Message.Attempt)
	assert.WithinDuration(t, time.Now(), d.Message.Time, 5*time.Minute)
}

func testPermanent(t *testing.T, f *fixture) {
	g := f.deadLetter(f.group("g", "orders"), "dlq", 5)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1), f.topic("dlq", 1)}, g))
	s := newSink()
	var calls atomic.Int32
	c.MustConsumer(f.name("g"), func(ctx context.Context, msg mqueue.TopicMessage) error {
		if string(msg.Value) == "bad" {
			calls.Add(1)
			return mqueue.Permanent(errors.New("bad format"))
		}
		return s.handle(ctx, msg)
	})
	f.send(c, "orders", mqueue.Message{Value: []byte("bad")}, mqueue.Message{Value: []byte("good")})
	stop := f.run(m)
	f.receive(s, 1)
	stop()

	assert.EqualValues(t, 1, calls.Load(), "a permanent error is not retried")
	dead, err := c.DeadLetters(f.ctx(), f.name("g"), mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, 1, dead[0].Attempts)
	assert.Equal(t, "bad format", dead[0].Error)
}

func testDrop(t *testing.T, f *fixture) {
	g := f.group("g", "orders")
	g.Attempts = Ptr(2)
	g.Backoff = Ptr(10 * time.Millisecond)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1)}, g))
	s := newSink()
	var calls atomic.Int32
	c.MustConsumer(f.name("g"), func(ctx context.Context, msg mqueue.TopicMessage) error {
		if string(msg.Value) == "bad" {
			calls.Add(1)
			return errors.New("boom")
		}
		return s.handle(ctx, msg)
	})
	f.send(c, "orders", mqueue.Message{Value: []byte("bad")}, mqueue.Message{Value: []byte("good")})
	stop := f.run(m)
	f.receive(s, 1)
	stop()

	assert.EqualValues(t, 2, calls.Load())
	assert.Zero(t, f.totalLag(c, "g"), "a dropped message is committed")
	_, err := c.DeadLetterPending(f.ctx(), f.name("g"))
	assert.ErrorIs(t, err, mqueue.ErrNoDeadLetter)
}

func testTenant(t *testing.T, f *fixture) {
	g := f.deadLetter(f.group("g", "orders"), "dlq", 1)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1), f.topic("dlq", 1)}, g))
	type seen struct {
		value, tenant string
		hasTenant     bool
		headers       map[string]string
	}
	got := make(chan seen, 10)
	var failing atomic.Bool
	failing.Store(true)
	c.MustConsumer(f.name("g"), func(ctx context.Context, msg mqueue.TopicMessage) error {
		id, err := mtenant.ID(ctx)
		got <- seen{string(msg.Value), id, err == nil, msg.Headers}
		if string(msg.Value) == "bad" && failing.Load() {
			return errors.New("boom")
		}
		return nil
	})
	next := func() seen {
		t.Helper()
		select {
		case s := <-got:
			return s
		case <-time.After(f.timeout):
			require.FailNow(t, "the handler was not called")
			return seen{}
		}
	}

	p := c.MustProducer(producerName)
	_, err := p.Send(mtenant.WithID(f.ctx(), "acme"), f.name("orders"), mqueue.Message{Value: []byte("bad")})
	require.NoError(t, err)
	_, err = p.Send(f.ctx(), f.name("orders"), mqueue.Message{Value: []byte("plain")})
	require.NoError(t, err)

	stop := f.run(m)
	assert.Equal(t, seen{"bad", "acme", true, nil}, next(), "the tenant of the sender is in the handler's context, not in the headers")
	assert.Equal(t, seen{"plain", "", false, nil}, next())
	stop()

	dead, err := c.DeadLetters(f.ctx(), f.name("g"), mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, "acme", dead[0].Tenant)
	assert.Empty(t, dead[0].Message.Headers)

	failing.Store(false)
	_, err = c.ReplayDeadLetters(f.ctx(), f.name("g"), mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Equal(t, seen{"bad", "acme", true, nil}, next(), "a replayed dead letter keeps its tenant")
}

func testMissingTopic(t *testing.T, f *fixture) {
	m, c := f.open(f.config([]mqueue.TopicConfig{f.topic("orders", 2), f.topic("missing", 1)},
		f.group("g", "orders"), f.group("lost", "missing")))
	c.MustConsumer(f.name("g"), newSink().handle)
	lost := c.MustConsumer(f.name("lost"), newSink().handle)

	infos, err := c.Topics(f.ctx())
	require.NoError(t, err)
	require.Len(t, infos, 2)
	assert.False(t, infos[0].Status.Exists)
	assert.False(t, infos[1].Status.Exists)

	created, err := c.CreateTopic(f.ctx(), f.name("orders"))
	require.NoError(t, err)
	assert.True(t, created)
	created, err = c.CreateTopic(f.ctx(), f.name("orders"))
	require.NoError(t, err)
	assert.False(t, created, "creating an existing topic changes nothing")

	infos, err = c.Topics(f.ctx())
	require.NoError(t, err)
	assert.Equal(t, f.name("orders"), infos[0].Name)
	assert.Equal(t, connName, infos[0].Connection)
	assert.True(t, infos[0].Status.Exists)
	assert.Equal(t, 2, infos[0].Status.Partitions)
	assert.Contains(t, []time.Duration{time.Hour, mqueue.RetentionByConfig, mqueue.RetentionUnknown}, infos[0].Status.Retention)
	assert.False(t, infos[1].Status.Exists)

	_, err = c.MustProducer(producerName).Send(f.ctx(), f.name("missing"), mqueue.Message{Value: []byte("x")})
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	_, _, err = c.CreateGroup(f.ctx(), f.name("lost"))
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	assert.ErrorIs(t, m.Run(f.ctx(), lost), mqueue.ErrTopicNotFound)
	assert.ErrorIs(t, m.Run(f.ctx()), mqueue.ErrTopicNotFound, "no consumer runs when a topic of one of them is missing")

	infos, err = c.Topics(f.ctx())
	require.NoError(t, err)
	assert.False(t, infos[1].Status.Exists, "sending and consuming never create a topic")
}

func testDeadLetters(t *testing.T, f *fixture) {
	g := f.deadLetter(f.group("g", "orders"), "dlq", 1)
	m, c := f.setup(f.config([]mqueue.TopicConfig{f.topic("orders", 1), f.topic("dlq", 1)}, g))
	group := f.name("g")

	var mu sync.Mutex
	failing := map[string]bool{"v0": true, "v1": true, "v2": true, "v3": true, "v4": true}
	var handled []mqueue.TopicMessage
	c.MustConsumer(group, func(_ context.Context, msg mqueue.TopicMessage) error {
		mu.Lock()
		defer mu.Unlock()
		if failing[string(msg.Value)] {
			return fmt.Errorf("cannot handle %s", msg.Value)
		}
		handled = append(handled, msg)
		return nil
	})
	fix := func(vals ...string) {
		mu.Lock()
		defer mu.Unlock()
		for _, v := range vals {
			delete(failing, v)
		}
	}

	var sent []mqueue.SendResult
	for i := range 5 {
		sent = append(sent, f.send(c, "orders", mqueue.Message{Key: "k", Value: []byte("v" + strconv.Itoa(i))})...)
	}
	stop := f.run(m)
	require.Eventually(t, func() bool { return f.pendingDeadLetters(c, "g") == 5 }, f.timeout, 50*time.Millisecond)
	stop()

	// 查看：按位置排序，可以限制条数；不移动游标
	all, err := c.DeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, all, 5)
	for i, d := range all {
		assert.Equal(t, "v"+strconv.Itoa(i), string(d.Message.Value))
		assert.Equal(t, sent[i].Offset, d.Message.Offset)
		assert.Equal(t, "cannot handle v"+strconv.Itoa(i), d.Error)
	}
	two, err := c.DeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, all[:2], two)
	one, err := c.DeadLetter(f.ctx(), group, all[1].Partition, all[1].Offset)
	require.NoError(t, err)
	assert.Equal(t, all[1], one)
	_, err = c.DeadLetter(f.ctx(), group, 0, all[4].Offset+1000)
	assert.ErrorIs(t, err, mqueue.ErrDeadLetterNotFound)
	_, err = c.DeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{Partitions: []int{7}})
	assert.Error(t, err, "the dead letter topic has no partition 7")
	assert.EqualValues(t, 5, f.pendingDeadLetters(c, "g"))

	// 跳过第一条：只移游标，跳过的还可以查看
	progress, err := c.SkipDeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 0, Count: 1, Next: all[0].Offset + 1}}, progress)
	assert.EqualValues(t, 4, f.pendingDeadLetters(c, "g"))
	skipped, err := c.DeadLetter(f.ctx(), group, 0, all[0].Offset)
	require.NoError(t, err)
	assert.Equal(t, all[0], skipped)

	// 重新处理：处理函数还是失败时停在第一条上，什么都不变
	progress, err = c.ReplayDeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{})
	var stopped *mqueue.DeadLetterError
	require.ErrorAs(t, err, &stopped)
	assert.Equal(t, all[1].Offset, stopped.Offset)
	assert.Equal(t, f.name("dlq"), stopped.Topic)
	assert.Empty(t, progress)
	assert.EqualValues(t, 4, f.pendingDeadLetters(c, "g"))

	// v1、v2 修好了，v3 还不行：处理两条后停在 v3 上
	fix("v1", "v2", "v4")
	progress, err = c.ReplayDeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{})
	require.ErrorAs(t, err, &stopped)
	assert.Equal(t, all[3].Offset, stopped.Offset)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 0, Count: 2, Next: all[3].Offset}}, progress)
	assert.EqualValues(t, 2, f.pendingDeadLetters(c, "g"))
	mu.Lock()
	require.Len(t, handled, 2)
	for i, msg := range handled {
		assert.Equal(t, "v"+strconv.Itoa(i+1), string(msg.Value))
		assert.Equal(t, f.name("orders"), msg.Topic, "the handler sees where the message came from")
		assert.Equal(t, sent[i+1].Partition, msg.Partition)
		assert.Equal(t, sent[i+1].Offset, msg.Offset)
		assert.Equal(t, "k", msg.Key)
		assert.Equal(t, 2, msg.Attempt, "one more than the attempts recorded on the dead letter")
	}
	mu.Unlock()

	// 都修好了：限制一条，再处理剩下的
	fix("v3")
	progress, err = c.ReplayDeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{Limit: 1, Partitions: []int{0}})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 0, Count: 1, Next: all[4].Offset}}, progress)
	progress, err = c.ReplayDeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 0, Count: 1, Next: all[4].Offset + 1}}, progress)
	assert.Zero(t, f.pendingDeadLetters(c, "g"))

	progress, err = c.ReplayDeadLetters(f.ctx(), group, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Empty(t, progress, "nothing left")
	assert.Zero(t, f.totalLag(c, "g"), "replaying writes nothing to the topic")
}
