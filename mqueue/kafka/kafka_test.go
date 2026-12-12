package kafka

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
)

// testBackend 是跑驱动测试的一个 Kafka。
type testBackend struct {
	name string
	// brokers 返回一个用例用的 broker 地址。
	brokers func(t *testing.T) []string
	// timeout 是一致性测试等待消息的最长时间。
	timeout time.Duration
	// setup 在一致性测试开始前调用一次，可以为空，如登记测试结束后的清理。
	setup func(t *testing.T)
}

// fakeBackend 给每个用例起一个进程内的假 Kafka（franz-go 的 kfake），不需要外部服务。
var fakeBackend = testBackend{name: "kfake", brokers: func(t *testing.T) []string { return fakeCluster(t) }, timeout: 20 * time.Second}

// testBackends 是驱动测试要跑的 Kafka：默认只有 kfake，集成测试时加上 DRUGOX_TEST_KAFKA_BROKERS 指向的 Kafka。
var testBackends = []testBackend{fakeBackend}

// fakeCluster 启动一个单 broker 的 kfake，测试结束时关闭，返回 broker 地址。
func fakeCluster(t *testing.T, opts ...kfake.Opt) []string {
	t.Helper()
	c, err := kfake.NewCluster(append([]kfake.Opt{kfake.NumBrokers(1)}, opts...)...)
	require.NoError(t, err, "start kfake")
	t.Cleanup(c.Close)
	return c.ListenAddrs()
}

// openConn 用 options 打开一个连接，测试结束时关闭。
func openConn(t *testing.T, options map[string]any) *conn {
	t.Helper()
	c, err := open(mqueue.DriverConfig{Name: "default", Options: options, Logger: slog.New(slog.NewTextHandler(testWriter{t}, nil))})
	require.NoError(t, err, "open")
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	return c.(*conn)
}

// createTopic 建一个 topic。
func createTopic(t *testing.T, c *conn, name string, partitions int) {
	t.Helper()
	require.NoError(t, c.CreateTopics(t.Context(), []mqueue.TopicSpec{{Name: name, Partitions: partitions}}), "create topic")
}

// publishValues 往 topic 的分区 0 发送 values，返回发送后的记录。
func publishValues(t *testing.T, c *conn, topic string, values ...string) []mqueue.Record {
	t.Helper()
	recs := make([]mqueue.Record, len(values))
	for i, v := range values {
		recs[i] = mqueue.Record{Topic: topic, Partition: 0, Value: []byte(v), Time: time.Now()}
	}
	require.NoError(t, c.Publish(t.Context(), recs), "publish")
	return recs
}

// seq 返回 from 到 to-1 的十进制字符串。
func seq(from, to int) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, strconv.Itoa(i))
	}
	return out
}

func TestConformance(t *testing.T) {
	for _, b := range testBackends {
		t.Run(b.name, func(t *testing.T) {
			if b.setup != nil {
				b.setup(t)
			}
			mqueuetest.Run(t, mqueuetest.Backend{
				Driver: Name,
				Options: func(t *testing.T) map[string]any {
					return map[string]any{"brokers": b.brokers(t), "create_topics": true}
				},
				Timeout: b.timeout,
			})
		})
	}
}

func TestOptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options map[string]any
		err     string
	}{
		{"no brokers", nil, "brokers is required"},
		{"blank brokers", map[string]any{"brokers": " , "}, "brokers is required"},
		{"password without username", map[string]any{"brokers": "127.0.0.1:9092", "password": "secret"},
			"username is required when password or sasl_mechanism is set"},
		{"unknown mechanism", map[string]any{"brokers": "127.0.0.1:9092", "username": "app", "sasl_mechanism": "gssapi"},
			`unknown sasl_mechanism "gssapi", use plain, scram-sha-256 or scram-sha-512`},
		{"unknown option", map[string]any{"brokers": "127.0.0.1:9092", "acks": "1"}, "decode options"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := open(mqueue.DriverConfig{Name: "default", Options: tc.options, Logger: slog.New(slog.DiscardHandler)})
			assert.ErrorContains(t, err, tc.err)
		})
	}

	t.Run("comma separated brokers", func(t *testing.T) {
		addrs := fakeCluster(t, kfake.NumBrokers(2))
		require.Len(t, addrs, 2)
		c := openConn(t, map[string]any{"brokers": addrs[0] + ", " + addrs[1], "create_topics": true})
		createTopic(t, c, "orders", 1)
	})
}

func TestCreateTopicsUnsupported(t *testing.T) {
	c := openConn(t, map[string]any{"brokers": fakeCluster(t)})
	err := c.CreateTopics(t.Context(), []mqueue.TopicSpec{{Name: "orders", Partitions: 1}})
	assert.ErrorIs(t, err, mqueue.ErrUnsupported)
	assert.ErrorContains(t, err, "set create_topics to true")
	st, err := c.Topics(t.Context(), []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.TopicStatus{{Name: "orders"}}, st, "not created")
}

// TestTopicsFresh 验证 Topics 不用缓存的元数据：别的客户端（如运维）给 topic 加了分区后马上查到新的分区数。
func TestTopicsFresh(t *testing.T) {
	for _, b := range testBackends {
		t.Run(b.name, func(t *testing.T) {
			brokers := b.brokers(t)
			c := openConn(t, map[string]any{"brokers": brokers, "create_topics": true})
			ops, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
			require.NoError(t, err)
			defer ops.Close()
			name := "fresh_" + strconv.FormatInt(time.Now().UnixNano(), 36)
			st, err := c.Topics(t.Context(), []string{name})
			require.NoError(t, err)
			assert.Equal(t, []mqueue.TopicStatus{{Name: name}}, st, "before create")
			createTopic(t, c, name, 1)
			t.Cleanup(func() { _, _ = c.adm.DeleteTopics(context.Background(), name) })
			st, err = c.Topics(t.Context(), []string{name})
			require.NoError(t, err)
			assert.Equal(t, []mqueue.TopicStatus{{Name: name, Exists: true, Partitions: 1}}, st, "after create")
			publishValues(t, c, name, "v") // 发送过的 topic 会进 franz-go 的元数据缓存

			resp, err := kadm.NewClient(ops).CreatePartitions(t.Context(), 2, name)
			require.NoError(t, err)
			require.NoError(t, resp.Error())
			require.Eventually(t, func() bool { // 用运维的客户端等新分区就绪，不碰连接自己的元数据缓存
				md, err := topicMetadata(t.Context(), ops, name)
				return err == nil && len(md[name].Partitions) == 3
			}, 10*time.Second, 50*time.Millisecond)
			st, err = c.Topics(t.Context(), []string{name})
			require.NoError(t, err)
			assert.Equal(t, []mqueue.TopicStatus{{Name: name, Exists: true, Partitions: 3}}, st, "after adding partitions")
		})
	}
}

func TestSASL(t *testing.T) {
	for _, mech := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		t.Run(mech, func(t *testing.T) {
			addrs := fakeCluster(t, kfake.EnableSASL(), kfake.Superuser(mech, "app", "secret"))
			opts := func(password string) map[string]any {
				return map[string]any{"brokers": addrs, "username": "app", "password": password, "sasl_mechanism": mech, "create_topics": true}
			}
			c := openConn(t, opts("secret"))
			createTopic(t, c, "orders", 1)
			publishValues(t, c, "orders", "v")

			bad := openConn(t, opts("wrong"))
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, err := bad.Topics(ctx, []string{"orders"})
			assert.ErrorContains(t, err, "SASL_AUTHENTICATION_FAILED", "wrong password")
		})
	}
}

// TestPauseResume 验证不调用 Next 时一个分区读出来的记录攒到 pauseAt 条就暂停拉取，取走到 resumeAt 条以下再恢复，
// 暂停期间写入的记录恢复后接着读到，不丢不重、按顺序。
func TestPauseResume(t *testing.T) {
	c := openConn(t, map[string]any{"brokers": fakeCluster(t), "create_topics": true})
	createTopic(t, c, "orders", 1)
	publishValues(t, c, "orders", seq(0, 150)...)

	paused := func(cl *claim) bool {
		_, ok := cl.g.cl.PauseFetchPartitions(nil)["orders"]
		return ok
	}
	buffered := func(cl *claim) int {
		cl.mu.Lock()
		defer cl.mu.Unlock()
		return len(cl.buf)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var got []string
	err := c.Consume(ctx, mqueue.ConsumeOptions{Group: "g", Topics: []string{"orders"}, Start: mqueue.StartEarliest, SessionTimeout: 10 * time.Second},
		func(ctx context.Context, mc mqueue.Claim) error {
			cl := mc.(*claim)
			if !assert.Eventually(t, func() bool { return buffered(cl) >= pauseAt }, 10*time.Second, 10*time.Millisecond, "records buffered") {
				return errors.New("no records")
			}
			assert.True(t, paused(cl), "paused once %d records are buffered", pauseAt)
			n := buffered(cl)
			recs := make([]mqueue.Record, 150)
			for i := range recs {
				recs[i] = mqueue.Record{Topic: "orders", Value: []byte(strconv.Itoa(150 + i)), Time: time.Now()}
			}
			if err := c.Publish(ctx, recs); err != nil {
				return err
			}
			time.Sleep(300 * time.Millisecond)
			assert.Equal(t, n, buffered(cl), "nothing is fetched while paused")

			// 取走到 resumeAt 条以下后恢复拉取，暂停期间写入的记录接着读到
			for len(got) < 300 {
				r, err := cl.Next(ctx)
				if err != nil {
					return err
				}
				got = append(got, string(r.Value))
			}
			assert.False(t, paused(cl), "resumed")
			if err := cl.Commit(ctx, "299"); err != nil {
				return err
			}
			cancel()
			return nil
		})
	require.NoError(t, err)
	assert.Equal(t, seq(0, 300), got, "every record once, in order")
	lags, err := c.Lag(t.Context(), "g", []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.PartitionLag{{Topic: "orders", Partition: 0, Committed: "299"}}, lags)
}

// TestDeletedRecords 验证分区前面的记录被删掉（如按保留时间）后，Read 从还保留着的最早一条开始，
// 没有提交过的消费组的积压只算还保留着的记录。
func TestDeletedRecords(t *testing.T) {
	c := openConn(t, map[string]any{"brokers": fakeCluster(t), "create_topics": true})
	createTopic(t, c, "orders", 1)
	recs := publishValues(t, c, "orders", seq(0, 5)...)
	resp, err := c.adm.DeleteRecords(t.Context(), kadm.Offsets{"orders": {0: {Topic: "orders", Partition: 0, At: 3, LeaderEpoch: -1}}})
	require.NoError(t, err)
	require.NoError(t, resp.Error())

	values := func(rs []mqueue.Record) []string {
		var out []string
		for _, r := range rs {
			out = append(out, string(r.Value))
		}
		return out
	}
	for _, from := range []string{"", recs[1].Position} {
		got, err := c.Read(t.Context(), "orders", 0, from, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{"3", "4"}, values(got), "read from %q", from)
	}
	lags, err := c.Lag(t.Context(), "new_group", []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.PartitionLag{{Topic: "orders", Partition: 0, Lag: 2}}, lags)

	_, err = c.Read(t.Context(), "orders", 1, "", 10)
	assert.ErrorContains(t, err, "topic orders has no partition 1")
	_, err = c.Read(t.Context(), "orders", 0, "x", 10)
	assert.EqualError(t, err, `invalid kafka position "x"`)
}

// TestConsumeFatalError 验证不能重试的错误（这里是 session_timeout 小于 broker 允许的最小值）让 Consume 返回错误。
func TestConsumeFatalError(t *testing.T) {
	c := openConn(t, map[string]any{"brokers": fakeCluster(t, kfake.GroupMinSessionTimeout(6*time.Second)), "create_topics": true})
	createTopic(t, c, "orders", 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err := c.Consume(ctx, mqueue.ConsumeOptions{Group: "g", Topics: []string{"orders"}, SessionTimeout: time.Second},
		func(ctx context.Context, _ mqueue.Claim) error {
			<-ctx.Done()
			return nil
		})
	assert.ErrorContains(t, err, "INVALID_SESSION_TIMEOUT")
	assert.NoError(t, ctx.Err(), "returns before the deadline")
}

// TestConsumeFnError 验证 fn 返回错误时 Consume 停掉别的分区、等它们返回后返回这个错误。
func TestConsumeFnError(t *testing.T) {
	c := openConn(t, map[string]any{"brokers": fakeCluster(t), "create_topics": true})
	createTopic(t, c, "orders", 2)
	publishValues(t, c, "orders", "v")
	boom := errors.New("boom")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	stopped := make(chan int, 2)
	err := c.Consume(ctx, mqueue.ConsumeOptions{Group: "g", Topics: []string{"orders"}, Start: mqueue.StartEarliest, SessionTimeout: 10 * time.Second},
		func(ctx context.Context, cl mqueue.Claim) error {
			defer func() { stopped <- cl.Partition() }()
			if cl.Partition() == 0 {
				if _, err := cl.Next(ctx); err != nil {
					return err
				}
				return boom
			}
			<-ctx.Done()
			return nil
		})
	assert.ErrorIs(t, err, boom)
	assert.NoError(t, ctx.Err(), "returns before the deadline")
	assert.ElementsMatch(t, []int{0, 1}, []int{<-stopped, <-stopped}, "both claims returned")
}

// testWriter 把日志写到 t.Log。
type testWriter struct{ t testing.TB }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(p))
	return len(p), nil
}
