package kafka

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestClientFailureContracts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := open(mqueue.DriverConfig{Options: map[string]any{"tls": true, "brokers": "[invalid"}, Logger: slog.Default()})
	require.ErrorContains(t, err, "invalid addr")
	c := openConn(t, map[string]any{"brokers": fakeCluster(t, kfake.SeedTopics(1, "log")), "create_topics": true})
	rows, err := c.Topics(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, rows)
	lags, err := c.Lag(ctx, "g", nil)
	require.NoError(t, err)
	require.Empty(t, lags)
	require.Error(t, c.CommitOffset(ctx, "g", "log", 0, "-1"))
	require.NoError(t, c.Publish(ctx, []mqueue.Record{{Topic: "log"}}))
	rs, err := c.Read(ctx, "log", 0, "0", 1)
	require.NoError(t, err)
	require.Len(t, rs, 1)
	require.NotNil(t, rs[0].Value, "empty messages are not tombstones")
	c.base = []kgo.Opt{kgo.SeedBrokers("[invalid")}
	_, err = c.Read(ctx, "log", 0, "0", 1)
	require.ErrorContains(t, err, "invalid addr")
	require.ErrorContains(t, c.Consume(ctx, mqueue.ConsumeOptions{Group: "g", Topics: []string{"log"}}, nil), "invalid addr")
	cancel()
	require.Error(t, c.Publish(ctx, []mqueue.Record{{Topic: "log"}}))
	require.Error(t, c.CreateTopics(ctx, []mqueue.TopicSpec{{Name: "new", Partitions: 1}}))
	_, err = c.Lag(ctx, "g", []string{"log"})
	require.Error(t, err)
	_, err = c.Read(ctx, "log", 0, "0", 1)
	require.ErrorContains(t, err, "list start offsets")
	_, err = c.topicsReady(ctx, []string{"log"})
	require.Error(t, err)
}

func TestBrokerResponses(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	broker, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "log"))
	require.NoError(t, err)
	t.Cleanup(broker.Close)
	c := openConn(t, map[string]any{"brokers": broker.ListenAddrs()})
	metadata := func(code int16, ps []kmsg.MetadataResponseTopicPartition) {
		broker.ControlKey(int16(kmsg.Metadata), func(req kmsg.Request) (kmsg.Response, error, bool) {
			r := req.ResponseKind().(*kmsg.MetadataResponse)
			r.Topics = []kmsg.MetadataResponseTopic{{Topic: kmsg.StringPtr("log"), ErrorCode: code, Partitions: ps}}
			return r, nil, true
		})
	}
	metadata(kerr.TopicAuthorizationFailed.Code, nil)
	_, err = c.Topics(ctx, []string{"log"})
	require.ErrorIs(t, err, kerr.TopicAuthorizationFailed)
	metadata(0, nil)
	ready, err := c.topicsReady(ctx, []string{"log"})
	require.NoError(t, err)
	require.False(t, ready)
	metadata(0, []kmsg.MetadataResponseTopicPartition{{Leader: -1}})
	ready, err = c.topicsReady(ctx, []string{"log"})
	require.NoError(t, err)
	require.False(t, ready)
	// 使用新客户端，避免上一个用例的无 leader 元数据还在缓存中。
	c = openConn(t, map[string]any{"brokers": broker.ListenAddrs()})
	broker.ControlKey(int16(kmsg.ListOffsets), func(req kmsg.Request) (kmsg.Response, error, bool) {
		in := req.(*kmsg.ListOffsetsRequest)
		if in.Topics[0].Partitions[0].Timestamp != -1 {
			return nil, nil, false
		}
		r := req.ResponseKind().(*kmsg.ListOffsetsResponse)
		r.Topics = []kmsg.ListOffsetsResponseTopic{{Topic: "log", Partitions: []kmsg.ListOffsetsResponseTopicPartition{{Partition: 0, ErrorCode: kerr.TopicAuthorizationFailed.Code}}}}
		return r, nil, true
	})
	_, err = c.Lag(ctx, "g", []string{"log"})
	require.ErrorIs(t, err, kerr.TopicAuthorizationFailed)
	require.ErrorContains(t, err, "list end offsets")
}

func TestClaimLifecycleEdges(t *testing.T) {
	cl := openConn(t, map[string]any{"brokers": fakeCluster(t)})
	g := &group{ctx: t.Context(), cl: cl.cl, claims: make(map[topicPartition]*claim), logger: slog.New(slog.DiscardHandler)}
	tp := topicPartition{"orders", 0}
	c := newClaim(g, tp)
	defer c.cancel()
	g.claims[tp] = c
	assignment := map[string][]int32{"orders": {0}}
	g.assigned(t.Context(), cl.cl, assignment)
	require.Same(t, c, g.claims[tp])
	g.stopped = true
	g.assigned(t.Context(), cl.cl, map[string][]int32{"other": {1}})
	require.Len(t, g.claims, 1)
	g.deliver(kgo.FetchTopicPartition{Topic: "orders"})
	require.Empty(t, c.buf)
	c.push(make([]*kgo.Record, pauseAt))
	require.True(t, c.paused)
	c.close()
	c.push([]*kgo.Record{{}})
	require.False(t, c.paused)
	require.Empty(t, c.buf)
	require.Error(t, c.Commit(t.Context(), "invalid"))
	close(c.done) // 此用例没有启动处理协程，模拟处理函数已经返回
	g.revoked(t.Context(), cl.cl, assignment)
	require.Empty(t, g.claims)
	fs := kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: "orders", Partitions: []kgo.FetchPartition{{Err: kerr.RequestTimedOut}}}}}}
	require.NoError(t, g.checkErrors(fs))
	_, err := readRange(t.Context(), 0, 1, 1, func(context.Context, int) kgo.Fetches { return fs })
	require.ErrorIs(t, err, kerr.RequestTimedOut)
	ctx, cancel := context.WithCancel(t.Context())
	_, err = readRange(ctx, 0, 1, 1, func(context.Context, int) kgo.Fetches { cancel(); return nil })
	require.ErrorIs(t, err, context.Canceled)
}

func TestWaitForLeaders(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	require.ErrorIs(t, waitForLeaders(ctx, func() (bool, error) { cancel(); return false, nil }), context.Canceled)
	calls := 0
	want := errors.New("metadata unavailable")
	err := waitForLeaders(t.Context(), func() (bool, error) {
		calls++
		if calls == 1 {
			return false, nil
		}
		return false, want
	})
	require.ErrorIs(t, err, want)
	require.Equal(t, 2, calls)
}
