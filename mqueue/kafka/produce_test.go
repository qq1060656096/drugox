package kafka

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/qq1060656096/drugox/mqueue"
)

// brokenProduce 让 cluster 收到写入请求时断开连接，模拟 Kafka 短暂断开：down 为 true 时断，改成 false 后恢复。
// requests 是收到过的写入请求数。
func brokenProduce(cluster *kfake.Cluster) (down *atomic.Bool, requests *atomic.Int32) {
	down, requests = new(atomic.Bool), new(atomic.Int32)
	cluster.ControlKey(int16(kmsg.Produce), func(kmsg.Request) (kmsg.Response, error, bool) {
		cluster.KeepControl()
		requests.Add(1)
		if down.Load() {
			return nil, errors.New("broker is down"), true
		}
		return nil, nil, false
	})
	return down, requests
}

// readValues 返回 topic 的分区 0 里的全部消息内容。
func readValues(t *testing.T, c *conn, topic string) []string {
	t.Helper()
	recs, err := c.Read(testCtx(t), topic, 0, 0, 100)
	require.NoError(t, err)
	var out []string
	for _, r := range recs {
		out = append(out, string(r.Value))
	}
	return out
}

// TestSendCanceled 检查 Kafka 短暂断开时，一次发送的 ctx 取消（如客户端断开）只影响它自己：它马上返回错误，
// 同一个分区里排在后面的别的发送照常写入。
func TestSendCanceled(t *testing.T) {
	for _, producer := range []string{"default", "fast"} {
		t.Run(producer, func(t *testing.T) {
			t.Parallel()
			cluster, err := kfake.NewCluster(kfake.NumBrokers(1))
			require.NoError(t, err)
			t.Cleanup(cluster.Close)
			c := openConn(t, cluster.ListenAddrs())
			createTopic(t, c, "orders", 1)
			down, requests := brokenProduce(cluster)
			send := func(ctx context.Context, value string) error {
				return c.Send(ctx, producer, []mqueue.Record{{Topic: "orders", Value: []byte(value)}})
			}
			require.NoError(t, send(testCtx(t), "warm up"))

			down.Store(true)
			before := requests.Load()
			ctx, cancel := context.WithCancel(testCtx(t))
			defer cancel()
			first := make(chan error, 1)
			go func() { first <- send(ctx, "canceled") }()
			require.Eventually(t, func() bool { return requests.Load() > before }, 5*time.Second, time.Millisecond, "the first record is on its way")
			others := make(chan error, 5)
			for range cap(others) {
				go func() { others <- send(testCtx(t), "waiting") }()
			}
			time.Sleep(50 * time.Millisecond) // 等它们排进同一个分区

			cancel()
			select {
			case err := <-first:
				assert.ErrorIs(t, err, context.Canceled)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "the canceled send did not return")
			}
			time.Sleep(500 * time.Millisecond) // 让 franz-go 至少重试一次
			down.Store(false)
			for range cap(others) {
				assert.NoError(t, <-others, "the sends that were not canceled")
			}
			waiting := slices.DeleteFunc(readValues(t, c, "orders"), func(v string) bool { return v != "waiting" })
			assert.Len(t, waiting, cap(others))
		})
	}
}

// TestSendAlreadyCanceled 检查 ctx 已经结束时一条都不写。
func TestSendAlreadyCanceled(t *testing.T) {
	c := openConn(t, fakeCluster(t))
	createTopic(t, c, "orders", 1)
	sendValues(t, c, "orders", "warm up")

	ctx, cancel := context.WithCancel(testCtx(t))
	cancel()
	require.ErrorIs(t, c.Send(ctx, "default", []mqueue.Record{{Topic: "orders", Value: []byte("late")}}), context.Canceled)
	sendValues(t, c, "orders", "after")
	assert.Equal(t, []string{"warm up", "after"}, readValues(t, c, "orders"))
}

// TestCanceledRecordExpires 检查调用方已经返回的消息不会一直留在后台：从发送算起过了 delivery_timeout 就放弃，
// 之后 Kafka 恢复了也不再写进去。
func TestCanceledRecordExpires(t *testing.T) {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	c := openConn(t, cluster.ListenAddrs())
	createTopic(t, c, "orders", 1)
	down, requests := brokenProduce(cluster)
	send := func(ctx context.Context, value string) error {
		return c.Send(ctx, "short", []mqueue.Record{{Topic: "orders", Value: []byte(value)}})
	}
	require.NoError(t, send(testCtx(t), "warm up"))

	down.Store(true)
	before := requests.Load()
	ctx, cancel := context.WithCancel(testCtx(t))
	defer cancel()
	expired := make(chan error, 1)
	go func() { expired <- send(ctx, "expired") }()
	require.Eventually(t, func() bool { return requests.Load() > before }, 5*time.Second, time.Millisecond, "the record is on its way")
	cancel()
	require.ErrorIs(t, <-expired, context.Canceled)
	time.Sleep(1500 * time.Millisecond) // delivery_timeout 是 1 秒
	down.Store(false)
	require.EventuallyWithT(t, func(ct *assert.CollectT) { assert.NoError(ct, send(testCtx(t), "after")) }, 10*time.Second, 10*time.Millisecond)
	assert.Equal(t, []string{"warm up", "after"}, readValues(t, c, "orders"))
}

// TestSendBufferFull 检查 franz-go 的缓冲满了、放不进新消息时，Send 仍然在 ctx 结束时返回。
func TestSendBufferFull(t *testing.T) {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	c := openConn(t, cluster.ListenAddrs())
	createTopic(t, c, "orders", 1)
	sendValues(t, c, "orders", "warm up")
	down, _ := brokenProduce(cluster)
	down.Store(true)

	recs := make([]mqueue.Record, 10_001) // franz-go 默认最多缓冲 10000 条
	for i := range recs {
		recs[i] = mqueue.Record{Topic: "orders", Value: []byte("v")}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	require.ErrorIs(t, c.Send(ctx, "default", recs), context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
}
