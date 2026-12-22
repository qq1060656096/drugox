package kafka

import (
	"context"
	"crypto/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/qq1060656096/drugox/mqueue"
)

// testCtx 返回 30 秒后超时的 ctx，测试结束时取消。
func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// createTopic 在 c 上建一个 topic，保留 1 小时。
func createTopic(t *testing.T, c *conn, name string, partitions int) {
	t.Helper()
	created, err := c.CreateTopic(testCtx(t), mqueue.TopicSpec{Name: name, Partitions: partitions, Retention: time.Hour})
	require.NoError(t, err)
	require.True(t, created)
}

// sendValues 用生产者 default 把 values 一条一条发到 topic 的 key 为 k 的分区，返回写入后的记录。
func sendValues(t *testing.T, c *conn, topic string, values ...string) []mqueue.Record {
	t.Helper()
	recs := make([]mqueue.Record, len(values))
	for i, v := range values {
		recs[i] = mqueue.Record{Topic: topic, Key: "k", Value: []byte(v)}
	}
	require.NoError(t, c.Send(testCtx(t), "default", recs))
	return recs
}

func TestSendToMissingTopic(t *testing.T) {
	// broker 允许自动建 topic 时也不会被建出来：驱动发的元数据请求都不要求自动建
	brokers := fakeCluster(t, kfake.AllowAutoTopicCreation())
	c := openConn(t, brokers)

	for _, send := range []func(context.Context, []mqueue.Record) error{
		func(ctx context.Context, recs []mqueue.Record) error { return c.Send(ctx, "default", recs) },
		c.SendDeadLetter,
	} {
		err := send(testCtx(t), []mqueue.Record{{Topic: "missing", Key: "k", Value: []byte("v")}})
		require.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	}
	sts, err := c.Topics(testCtx(t), []string{"missing"})
	require.NoError(t, err)
	assert.False(t, sts[0].Exists, "sending does not create the topic")

	_, err = c.Read(testCtx(t), "missing", 0, 0, 1)
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	_, err = c.Lag(testCtx(t), "g", []string{"missing"})
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	_, err = c.InitOffsets(testCtx(t), "g", []string{"missing"}, mqueue.OffsetEarliest)
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)

	sts, err = c.Topics(testCtx(t), []string{"missing"})
	require.NoError(t, err)
	assert.False(t, sts[0].Exists, "reading does not create the topic either")
}

// TestLargeDeadLetter 检查别的系统写的、超过 mqueue.MaxMessageBytes 的消息能进死信：只受死信 topic 的 max.message.bytes 限制，
// 太小时错误指出要调大哪一项，调大以后不用重启就能写进去。
func TestLargeDeadLetter(t *testing.T) {
	c := openConn(t, fakeCluster(t))
	createTopic(t, c, "dlq", 1)
	value := make([]byte, 2<<20)
	_, err := rand.Read(value) // 压缩不了的内容：broker 按压缩后的大小检查
	require.NoError(t, err)
	dead := func() []mqueue.Record { return []mqueue.Record{{Topic: "dlq", Key: "k", Value: value}} }

	err = c.SendDeadLetter(testCtx(t), dead())
	require.ErrorIs(t, err, kerr.MessageTooLarge)
	assert.ErrorContains(t, err, "the message has 2097153 bytes, raise max.message.bytes of topic dlq")

	limit := "4194304"
	_, err = c.kadm.AlterTopicConfigs(testCtx(t), []kadm.AlterConfig{{Name: "max.message.bytes", Value: &limit}}, "dlq")
	require.NoError(t, err)
	require.NoError(t, c.SendDeadLetter(testCtx(t), dead()))
	got, err := c.Read(testCtx(t), "dlq", 0, 0, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, value, got[0].Value)
}

func TestSendReturnsAtDeadline(t *testing.T) {
	t.Run("broker never reachable", func(t *testing.T) {
		c := openConn(t, []string{"127.0.0.1:1"}) // 没有服务在听的端口
		for _, producer := range []string{"default", "fast"} {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			start := time.Now()
			err := c.Send(ctx, producer, []mqueue.Record{{Topic: "orders", Value: []byte("v")}})
			cancel()
			require.Error(t, err)
			assert.Less(t, time.Since(start), 5*time.Second, "producer %s returns soon after the deadline", producer)
		}
	})

	t.Run("broker goes away after the topic is known", func(t *testing.T) {
		cluster, err := kfake.NewCluster(kfake.NumBrokers(1))
		require.NoError(t, err)
		defer cluster.Close()
		c := openConn(t, cluster.ListenAddrs())
		createTopic(t, c, "orders", 1)
		for _, producer := range []string{"default", "fast"} {
			require.NoError(t, c.Send(testCtx(t), producer, []mqueue.Record{{Topic: "orders", Value: []byte("ok")}}))
		}
		cluster.Close()

		for _, producer := range []string{"default", "fast"} {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			start := time.Now()
			err := c.Send(ctx, producer, []mqueue.Record{{Topic: "orders", Key: "k", Value: []byte("v")}})
			cancel()
			require.Error(t, err, "producer %s", producer)
			assert.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Less(t, time.Since(start), 5*time.Second, "producer %s returns soon after the deadline", producer)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		assert.Error(t, c.SendDeadLetter(ctx, []mqueue.Record{{Topic: "orders", Value: []byte("v")}}))
	})
}

func TestSendResult(t *testing.T) {
	c := openConn(t, fakeCluster(t))
	createTopic(t, c, "orders", 3)
	recs := []mqueue.Record{
		{Topic: "orders", Key: "A1001", Value: []byte("a"), Headers: []mqueue.Header{{Key: "h", Value: []byte("1")}}},
		{Topic: "orders", Key: "A1001", Value: nil},
		{Topic: "orders", Value: []byte("no key")},
	}
	require.NoError(t, c.Send(testCtx(t), "fast", recs))
	want := mqueue.KeyPartition("A1001", 3)
	assert.Equal(t, want, recs[0].Partition)
	assert.Equal(t, want, recs[1].Partition)
	assert.Equal(t, recs[0].Offset+1, recs[1].Offset)
	assert.Equal(t, recs[0].Time, recs[0].Time.Truncate(time.Millisecond), "the time has the precision kafka keeps")

	got, err := c.Read(testCtx(t), "orders", want, recs[0].Offset, 2)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "A1001", got[0].Key)
	assert.Equal(t, []mqueue.Header{{Key: "h", Value: []byte("1")}}, got[0].Headers)
	assert.Equal(t, recs[0].Time, got[0].Time)
	assert.Empty(t, got[1].Value)
}

func TestRead(t *testing.T) {
	c := openConn(t, fakeCluster(t))
	createTopic(t, c, "dlq", 2)
	recs := sendValues(t, c, "dlq", "a", "b", "c")
	p := recs[0].Partition
	values := func(rs []mqueue.Record) []string {
		var out []string
		for _, r := range rs {
			out = append(out, string(r.Value))
		}
		return out
	}

	got, err := c.Read(testCtx(t), "dlq", p, 0, 100)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, values(got), "reading stops at the end without waiting")

	got, err = c.Read(testCtx(t), "dlq", p, recs[1].Offset, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, values(got))

	got, err = c.Read(testCtx(t), "dlq", p, recs[2].Offset+1, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "nothing after the end")

	got, err = c.Read(testCtx(t), "dlq", 1-p, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, got, "an empty partition")

	_, err = c.Read(testCtx(t), "dlq", 5, 0, 10)
	assert.ErrorContains(t, err, "topic dlq has no partition 5")
}

func TestOffsets(t *testing.T) {
	c := openConn(t, fakeCluster(t))
	createTopic(t, c, "orders", 2)
	recs := sendValues(t, c, "orders", "a", "b", "c")
	p := recs[0].Partition

	t.Run("commit offset shows in lag", func(t *testing.T) {
		lags, err := c.Lag(testCtx(t), "dead", []string{"orders"})
		require.NoError(t, err)
		require.Len(t, lags, 2)
		assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: p, Committed: -1, Lag: 3}, lags[p])

		require.NoError(t, c.CommitOffset(testCtx(t), "dead", "orders", p, recs[1].Offset))
		lags, err = c.Lag(testCtx(t), "dead", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: p, Committed: recs[1].Offset, Lag: 2}, lags[p])
		assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: 1 - p, Committed: -1, Lag: 0}, lags[1-p])

		assert.Error(t, c.CommitOffset(testCtx(t), "dead", "orders", -1, 0))
	})

	t.Run("init offsets", func(t *testing.T) {
		n, err := c.InitOffsets(testCtx(t), "latest", []string{"orders", "orders"}, mqueue.OffsetLatest)
		require.NoError(t, err)
		assert.Equal(t, 2, n)
		lags, err := c.Lag(testCtx(t), "latest", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, recs[2].Offset+1, lags[p].Committed)
		assert.Zero(t, lags[p].Lag)

		// 已经有位置的分区不动
		require.NoError(t, c.CommitOffset(testCtx(t), "partial", "orders", p, recs[0].Offset+1))
		n, err = c.InitOffsets(testCtx(t), "partial", []string{"orders"}, mqueue.OffsetLatest)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		lags, err = c.Lag(testCtx(t), "partial", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, recs[0].Offset+1, lags[p].Committed)
	})

	t.Run("a running group is left alone", func(t *testing.T) {
		ctx, cancel := context.WithCancel(testCtx(t))
		done := make(chan error, 1)
		go func() {
			done <- c.Consume(ctx, mqueue.ConsumeOptions{
				GroupID: "running", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest,
				SessionTimeout: 10 * time.Second, RebalanceTimeout: time.Minute,
			}, func(ctx context.Context, cl mqueue.Claim) error {
				for {
					if _, err := cl.Next(ctx); err != nil {
						return nil
					}
				}
			})
		}()
		require.Eventually(t, func() bool {
			running, err := c.groupRunning(testCtx(t), "running")
			return err == nil && running
		}, 20*time.Second, 50*time.Millisecond)

		n, err := c.InitOffsets(testCtx(t), "running", []string{"orders"}, mqueue.OffsetEarliest)
		require.NoError(t, err)
		assert.Zero(t, n, "the running members decide by auto_offset_reset")
		assert.Error(t, c.CommitOffset(testCtx(t), "running", "orders", p, 1), "the broker rejects commits from outside a running group")

		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(20 * time.Second):
			require.FailNow(t, "Consume did not return")
		}
		n, err = c.InitOffsets(testCtx(t), "running", []string{"orders"}, mqueue.OffsetEarliest)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "once the members left, the offsets can be set")
	})
}

// TestCoordinatorNotReady 模拟新集群上第一次用到消费组：broker 正在建 __consumer_offsets，前几次找协调者都失败。
func TestCoordinatorNotReady(t *testing.T) {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	c := openConn(t, cluster.ListenAddrs())
	createTopic(t, c, "orders", 2)

	var failures atomic.Int32
	cluster.ControlKey(int16(kmsg.FindCoordinator), func(req kmsg.Request) (kmsg.Response, error, bool) {
		if failures.Add(1) > 3 {
			return nil, nil, false
		}
		cluster.KeepControl()
		resp := req.ResponseKind().(*kmsg.FindCoordinatorResponse)
		resp.ErrorCode = kerr.CoordinatorNotAvailable.Code
		for _, key := range req.(*kmsg.FindCoordinatorRequest).CoordinatorKeys {
			co := kmsg.NewFindCoordinatorResponseCoordinator()
			co.Key, co.ErrorCode = key, kerr.CoordinatorNotAvailable.Code
			resp.Coordinators = append(resp.Coordinators, co)
		}
		return resp, nil, true
	})
	n, err := c.InitOffsets(testCtx(t), "g", []string{"orders"}, mqueue.OffsetEarliest)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Greater(t, failures.Load(), int32(3), "the first lookups failed")
}

func TestConsumeRejected(t *testing.T) {
	// session_timeout 超出 broker 允许的范围：broker 拒绝加入消费组，再试也没用，Consume 返回错误
	c := openConn(t, fakeCluster(t, kfake.GroupMaxSessionTimeout(20*time.Second)))
	createTopic(t, c, "orders", 1)

	done := make(chan error, 1)
	go func() {
		done <- c.Consume(testCtx(t), mqueue.ConsumeOptions{
			GroupID: "g", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest,
			SessionTimeout: time.Minute, RebalanceTimeout: time.Minute,
		}, func(ctx context.Context, cl mqueue.Claim) error {
			<-ctx.Done()
			return nil
		})
	}()
	select {
	case err := <-done:
		assert.Error(t, err)
	case <-time.After(20 * time.Second):
		require.FailNow(t, "Consume did not return")
	}
}
