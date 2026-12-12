package mqueue_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

// deadLetterManager 创建 Manager：send_email 有重试 topic retry 和 2 个分区的死信 topic dlq，no_retry 只有死信 topic dlq2，
// no_dlq 没有死信 topic。create 为 true 时建好所有 topic。
func deadLetterManager(t *testing.T, create bool) (*mqueue.Manager, mqueue.Conn) {
	t.Helper()
	cfg := storeConfig(t)
	cfg.Topics["dlq"] = mqueue.TopicConfig{Connection: "default", Partitions: 2, Retention: ptr(time.Duration(0))}
	cfg.Topics["dlq2"] = mqueue.TopicConfig{Connection: "default", Partitions: 1, Retention: ptr(time.Duration(0))}
	cfg.Consumers["no_retry"] = mqueue.ConsumerConfig{DeadLetterTopic: ptr("dlq2")}
	cfg.Consumers["no_dlq"] = mqueue.ConsumerConfig{DeadLetterTopic: ptr("")}
	m, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{
		sendEmail(),
		{Name: "no_retry", Topics: []string{"orders"}, Handler: noop},
		{Name: "no_dlq", Topics: []string{"orders"}, Handler: noop},
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	if create {
		require.NoError(t, m.CreateTopics(t.Context()))
	}
	conn, err := m.Conn("default")
	require.NoError(t, err)
	return m, conn
}

// writeDeadLetters 往 dlq 的分区 partition 写 n 条死信，内容是 0、1、2……，像消费者转进来的一样带着原消息的 header。
func writeDeadLetters(t *testing.T, conn mqueue.Conn, partition, n int) {
	t.Helper()
	recs := make([]mqueue.Record, n)
	for i := range recs {
		v := strconv.Itoa(i)
		recs[i] = mqueue.Record{Topic: "dlq", Partition: partition, Key: "k" + v, Value: []byte(v), Time: time.Now(), Headers: []mqueue.Header{
			{Key: "h", Value: []byte("x")},
			{Key: mqueue.HeaderTopic, Value: []byte("orders")},
			{Key: mqueue.HeaderPartition, Value: []byte("1")},
			{Key: mqueue.HeaderPosition, Value: []byte(v)},
			{Key: mqueue.HeaderTime, Value: []byte("2026-12-12T10:00:00Z")},
			{Key: mqueue.HeaderAttempts, Value: []byte("2")},
			{Key: mqueue.HeaderTenant, Value: []byte("shop_1")},
			{Key: mqueue.HeaderConsumer, Value: []byte("send_email")},
			{Key: mqueue.HeaderError, Value: []byte("boom")},
		}}
	}
	require.NoError(t, conn.Publish(t.Context(), recs))
}

func TestDeadLetterErrors(t *testing.T) {
	m, _ := deadLetterManager(t, true)
	ctx := t.Context()
	_, err := m.DeadLetterLag(ctx, "nope")
	assert.ErrorIs(t, err, mqueue.ErrConsumerNotFound)
	_, err = m.DeadLetters(ctx, "no_dlq", mqueue.DeadLetterFilter{})
	assert.ErrorIs(t, err, mqueue.ErrNoDeadLetterTopic)
	_, err = m.ReplayDeadLetters(ctx, "no_retry", mqueue.DeadLetterFilter{})
	assert.EqualError(t, err, "mqueue: consumer no_retry has no retry topic, replay moves dead letters to its first retry topic: "+
		"add one to queue.consumers.no_retry.retry")
	_, err = m.SkipDeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{Partitions: []int{2}})
	assert.EqualError(t, err, "mqueue: topic dlq has no partition 2, it has 2")
	_, err = m.DeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{Limit: -1})
	assert.EqualError(t, err, "mqueue: dead letter limit must not be negative, got -1")
	_, err = m.DeadLetter(ctx, "send_email", 0, "5")
	assert.ErrorIs(t, err, mqueue.ErrDeadLetterNotFound)
	assert.EqualError(t, err, "mqueue: dead letter not found: dlq partition 0 position 5")
	_, err = m.DeadLetter(ctx, "send_email", -1, "0")
	assert.EqualError(t, err, "mqueue: topic dlq has no partition -1, it has 2")

	missing, _ := deadLetterManager(t, false)
	_, err = missing.DeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{})
	assert.ErrorIs(t, err, mqueue.ErrTopicMismatch, "the dead letter topic does not exist")
}

func TestDeadLetterBatches(t *testing.T) {
	m, conn := deadLetterManager(t, true)
	ctx := t.Context()
	writeDeadLetters(t, conn, 0, 150) // 超过一批
	writeDeadLetters(t, conn, 1, 2)

	letters, err := m.DeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{Limit: 151})
	require.NoError(t, err)
	require.Len(t, letters, 151, "limit across partitions")
	assert.Equal(t, mqueue.DeadLetter{
		Partition: 0, Position: "0", Time: letters[0].Time,
		Message: mqueue.Message{
			Key: "k0", Value: []byte("0"), Headers: []mqueue.Header{{Key: "h", Value: []byte("x")}},
			Time: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC), Topic: "orders", Partition: 1, Position: "0",
		},
		Attempts: 2, Error: "boom", Tenant: "shop_1",
	}, letters[0])
	assert.Equal(t, "149", letters[149].Position)
	assert.Equal(t, 1, letters[150].Partition, "then partition 1")

	progress, err := m.SkipDeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{Partitions: []int{1}, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 1, Count: 1, Position: "0"}}, progress)
	letters, err = m.DeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{Partitions: []int{1}})
	require.NoError(t, err)
	require.Len(t, letters, 1)
	assert.Equal(t, "1", letters[0].Position, "after the cursor")

	progress, err = m.SkipDeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 0, Count: 150, Position: "149"}, {Partition: 1, Count: 1, Position: "1"}}, progress,
		"batches of a partition add up")
	lags, err := m.DeadLetterLag(ctx, "send_email")
	require.NoError(t, err)
	assert.Equal(t, []mqueue.PartitionLag{
		{Topic: "dlq", Partition: 0, Committed: "149"},
		{Topic: "dlq", Partition: 1, Committed: "1"},
	}, lags)
	letters, err = m.DeadLetters(ctx, "send_email", mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Empty(t, letters)
	_, err = m.DeadLetter(ctx, "send_email", 0, "3")
	assert.NoError(t, err, "skipped dead letters can still be read")
}

func TestReplayDeadLetters(t *testing.T) {
	m, conn := deadLetterManager(t, true)
	writeDeadLetters(t, conn, 1, 3)

	// memory 驱动只有 Publish 检查 ctx：写入失败时游标不动
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	progress, err := m.ReplayDeadLetters(canceled, "send_email", mqueue.DeadLetterFilter{})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, progress)
	letters, err := m.DeadLetters(t.Context(), "send_email", mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	assert.Len(t, letters, 3, "nothing moved when the write fails")

	start := time.Now()
	progress, err = m.ReplayDeadLetters(t.Context(), "send_email", mqueue.DeadLetterFilter{Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, []mqueue.DeadLetterProgress{{Partition: 1, Count: 2, Position: "1"}}, progress)
	recs, err := conn.Read(t.Context(), "retry", 0, "", 10)
	require.NoError(t, err)
	require.Len(t, recs, 2, "moved to the first retry topic")
	for i, r := range recs {
		assert.Equal(t, "k"+strconv.Itoa(i), r.Key)
		assert.False(t, r.Time.Before(start.Truncate(time.Millisecond)), "the retry delay counts from the replay")
		assert.Equal(t, []mqueue.Header{
			{Key: "h", Value: []byte("x")},
			{Key: mqueue.HeaderTopic, Value: []byte("orders")},
			{Key: mqueue.HeaderPartition, Value: []byte("1")},
			{Key: mqueue.HeaderPosition, Value: []byte(strconv.Itoa(i))},
			{Key: mqueue.HeaderTime, Value: []byte("2026-12-12T10:00:00Z")},
			{Key: mqueue.HeaderAttempts, Value: []byte("2")},
			{Key: mqueue.HeaderTenant, Value: []byte("shop_1")},
		}, r.Headers, "original message kept, no dead letter consumer or error")
	}
	letters, err = m.DeadLetters(t.Context(), "send_email", mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, letters, 1)
	assert.Equal(t, "2", letters[0].Position)
}
